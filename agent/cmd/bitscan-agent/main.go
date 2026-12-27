// Command bitscan-agent is the network-facing agent (TS §3.1–§3.5): it
// enrols, heartbeats, pulls jobs, uploads inventory, hands whole compliance
// jobs to bitscan-runner and posts their spooled results. It runs no plugin
// command, opens no listening socket and writes only its state directory.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"sync"
	"syscall"
	"time"

	"bitscan.local/agent/internal/agent/cmaxclient"
	"bitscan.local/agent/internal/agent/config"
	"bitscan.local/agent/internal/agent/enrol"
	"bitscan.local/agent/internal/agent/loops"
	"bitscan.local/agent/internal/agent/runnerclient"
	"bitscan.local/agent/internal/agent/schedule"
	"bitscan.local/agent/internal/agent/state"
	"bitscan.local/agent/internal/agent/token"
	"bitscan.local/agent/internal/agent/transport"
	"bitscan.local/agent/internal/inventory"
	"bitscan.local/agent/internal/spool"
)

// version is set by the build: -ldflags "-X main.version=<version>" (TASK-102).
var version string

// shutdownGrace is how long in-flight calls get after SIGTERM (plan TASK-101).
const shutdownGrace = 5 * time.Second

// memoryLimit makes the garbage collector work harder before the unit's
// MemoryMax=128M is reached: one ClusterMAX file alone may take 64 MiB.
const memoryLimit = 104 << 20

func main() { os.Exit(run()) }

// run returns the exit code: 1 for a start-up refusal, 0 after SIGTERM or
// SIGINT. After a 401 or a refused enrolment it stays up idle until a signal,
// so a restart loop never resends to the manager (#81 (a)).
func run() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	debug.SetMemoryLimit(memoryLimit)
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if version == "" {
		log.Error("start-up refused: the binary was built without a version")
		return 1
	}
	cfg, err := config.Load(config.Path)
	if err != nil {
		return refuse(log, err)
	}
	var level slog.Level
	if level.UnmarshalText([]byte(cfg.LogLevel)) != nil {
		level = slog.LevelInfo
	}
	log = slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))
	// Non-dumpable before any kubeconfig can be fetched (TS §3.8).
	if err := cmaxclient.Harden(); err != nil {
		return refuse(log, err)
	}

	machineID, err := enrol.ReadMachineID(enrol.MachineIDPath)
	if err != nil {
		return refuse(log, err)
	}
	store, err := state.Open(cfg.StateDir)
	if err != nil {
		return refuse(log, err)
	}
	defer func() { _ = store.Close() }()
	tlsCfg, err := managerTLS(cfg, log)
	if err != nil {
		return refuse(log, err)
	}
	client, err := transport.NewClient(cfg.ManagerURL, tlsCfg, machineID)
	if err != nil {
		return refuse(log, err)
	}
	clock := schedule.RealClock{}
	seen, err := store.LoadSeen(clock.Now)
	if err != nil {
		return refuse(log, err)
	}

	enroller := &enrol.Enroller{Client: client, Store: store, MachineID: machineID, AgentVersion: version, Clock: clock, Log: log}
	res, err := enroller.Start(ctx)
	switch {
	case ctx.Err() != nil:
		return 0
	case errors.Is(err, enrol.ErrNoCredentials):
		return refuse(log, err)
	case err != nil:
		log.Error("enrolment did not complete; the agent stays idle until it is restarted", "reason", err.Error())
		<-ctx.Done()
		return 0
	}

	// The result spool (TS §3.3 L226). Without it compliance jobs are refused
	// and logged; inventory still runs (TS §1.1 G2).
	sp, dropped, spErr := spool.Open(filepath.Join(cfg.StateDir, "spool"), int64(cfg.SpoolMaxMB)<<20, clock.Now)
	spoolBytes := func() int64 { return 0 }
	if spErr == nil {
		defer func() { _ = sp.Close() }()
		sp.Log = log
		spoolBytes = sp.Size
	}

	holder := token.NewHolder(res.Token)
	r := loops.NewRun(ctx, loops.Deps{
		Client:             client,
		Tokens:             holder,
		Rotator:            token.NewRotator(client, store, holder, res.AgentID),
		AgentID:            res.AgentID,
		Version:            version,
		Clock:              clock,
		Rand:               schedule.CryptoSource{},
		Log:                log,
		JobPullSeconds:     cfg.JobPullSeconds,
		MaxParallelPlugins: cfg.MaxParallelPlugins,
		MaxParallelJobs:    cfg.MaxParallelJobs,
		SpoolBytes:         spoolBytes,
	})
	inv := loops.NewInventory(r, inventory.CollectBody)
	var wg sync.WaitGroup
	var comp loops.ComplianceHandler  // nil: compliance jobs are refused
	var audit loops.ComplianceHandler // nil: cluster_audit jobs are refused
	if spErr != nil {
		log.Error("the result spool could not be opened; compliance jobs are refused", "reason", spErr.Error())
		r.SetLastError("spool: not opened; compliance jobs refused")
	} else {
		for _, d := range dropped {
			log.Warn("spooled results dropped at start", "job_id", string(d.Job), "items", d.Items, "reason", d.Reason)
			r.SetLastError("spool: results dropped at start (" + d.Reason + ")")
		}
		sender := loops.NewSender(r, sp)
		wg.Go(sender.Loop)
		comp = &loops.Compliance{Run: r, Spool: sp, Sender: sender, Runner: &runnerclient.Client{}}
		audit = &loops.ClusterAudit{Run: r, Spool: sp, Sender: sender, Auditor: &cmaxclient.Client{}}
	}
	wg.Go(r.Heartbeat)
	wg.Go((&loops.Puller{Run: r, Seen: seen, Inventory: inv, Compliance: comp, ClusterAudit: audit}).Loop)
	wg.Go(func() { inv.Watch(r.Context(), inventory.NewWatcher(inventory.DpkgDir, clock)) })
	log.Info("bitscan-agent started", "version", version, "agent_id", string(res.AgentID))

	<-ctx.Done() // a 401 stops the loops but not the process (#81 (a))
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(shutdownGrace):
		log.Warn("shutdown: work still in flight after 5 s; exiting")
	}
	return 0
}

// managerTLS picks how the manager is checked (owner decision 2026-12-27): by
// its CA when ca_file is set, by its key when manager_spki_sha256 is set, and
// otherwise not at all. Nothing about the manager is ever recorded.
func managerTLS(cfg config.Config, log *slog.Logger) (*tls.Config, error) {
	if cfg.CAFile != "" {
		return transport.NewTLSConfig(cfg.CAFile, cfg.ManagerSPKISHA256, "")
	}
	if cfg.ManagerSPKISHA256 == "" {
		log.Warn("the manager's certificate is not checked; set ca_file or manager_spki_sha256 to check it")
	}
	return transport.NewNoCAConfig(cfg.ManagerSPKISHA256)
}

// refuse logs one start-up refusal and returns exit code 1. The error texts
// of these packages are fixed and never hold a token or a body.
func refuse(log *slog.Logger, err error) int {
	log.Error("start-up refused", "reason", err.Error())
	return 1
}
