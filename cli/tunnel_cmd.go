package main

import (
	"context"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/magnusfroste/garageai/cli/internal/energy"
	"github.com/magnusfroste/garageai/cli/internal/service"
	"github.com/magnusfroste/garageai/cli/internal/tunnel"
)

// tunnelCmd is `garageai tunnel`: this garage's tunnel to the gateway, kept up until stopped. The
// installed service runs it. It needs the config connect wrote (transport "tunnel") and the key.
func tunnelCmd() int {
	cfg, err := service.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "garageai tunnel: no configuration:", err, "(run garageai connect)")
		return 2
	}
	if cfg.Transport != "tunnel" || cfg.MeshIP == "" || cfg.HubPublicKey == "" || cfg.HubEndpoint == "" {
		fmt.Fprintln(os.Stderr, "garageai tunnel: this garage is not set up for the GarageAI tunnel (run garageai connect)")
		return 2
	}
	key, err := os.ReadFile(service.TunnelKeyPath())
	if err != nil {
		fmt.Fprintln(os.Stderr, "garageai tunnel: no key:", err)
		return 2
	}
	addr, err := netip.ParseAddr(cfg.MeshIP)
	if err != nil {
		fmt.Fprintln(os.Stderr, "garageai tunnel: bad tunnel address:", cfg.MeshIP)
		return 2
	}
	loop := func(ctx context.Context) int {
		return tunnelLoop(ctx, cfg, strings.TrimSpace(string(key)), addr)
	}
	if handled, code := runAsWindowsService(loop); handled {
		return code
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return loop(ctx)
}

// tunnelLoop is the tunnel service until ctx ends. On macOS and Linux this process, which is root for
// the power meter and the heartbeat, leaves everything that touches the network to a process without
// rights (runConfined).
func tunnelLoop(ctx context.Context, cfg *service.Config, key string, addr netip.Addr) int {
	logf := tunnelLog
	tunnel.MakeReadable = service.MakeUserReadable
	net := network{Key: key, HubPublicKey: cfg.HubPublicKey, HubEndpoint: cfg.HubEndpoint, Address: addr, Port: cfg.Port}
	go energy.Run(energy.Path(), 5*time.Second, func() bool { return tunnel.InFlight() > 0 }, ctx.Done()) // tokens per kWh
	go tunnel.FlushStatsEvery(30*time.Second, ctx.Done())                                                 // the garage's own request timings, for the heartbeat
	go watchState(ctx, logf)                                                                              // a pause or a manager's state change: heartbeat at once
	if !runConfined(ctx, net, logf) {
		net.run(ctx, logf)
	}
	logf("tunnel stopped")
	return 0
}

// network is all the network half of the tunnel needs to know: no register token, no runtime key.
type network struct {
	Key          string     `json:"key"`
	HubPublicKey string     `json:"hub_public_key"`
	HubEndpoint  string     `json:"hub_endpoint"`
	Address      netip.Addr `json:"address"`
	Port         int        `json:"port"`
}

// run keeps the tunnel up until ctx ends.
func (n network) run(ctx context.Context, logf func(string, ...any)) {
	for ctx.Err() == nil {
		t, err := tunnel.Start(tunnel.Config{PrivateKey: n.Key, HubPublicKey: n.HubPublicKey, HubEndpoint: n.HubEndpoint,
			Address: n.Address, Forwards: map[uint16]string{uint16(n.Port): fmt.Sprintf("127.0.0.1:%d", n.Port)}, Logf: logf})
		if err != nil {
			logf("could not start the tunnel: %v; retrying in 10 s", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Second):
			}
			continue
		}
		logf("tunnel up: %s via %s, Door %s", n.Address, n.HubEndpoint, version)
		go t.Watch(ctx)
		// Report the state now and then, and restart the tunnel if the hub has been silent too long
		// (the hub's key or endpoint changed, or something is wedged that a rebind did not fix).
		up := false
		tick := time.NewTicker(30 * time.Second)
		for ctx.Err() == nil {
			select {
			case <-ctx.Done():
			case <-tick.C:
			}
			if ctx.Err() != nil {
				break
			}
			hs := t.LastHandshake()
			if !hs.IsZero() && time.Since(hs) < 3*time.Minute {
				if !up {
					logf("connected to the hub (handshake %s ago)", time.Since(hs).Round(time.Second))
					up = true
				}
			} else if up || time.Since(hs) > 5*time.Minute {
				logf("no handshake with the hub for %s; reconnecting", time.Since(hs).Round(time.Second))
				up = false
				_ = t.Rebind()
				if time.Since(hs) > 10*time.Minute {
					break // a full restart of the tunnel
				}
			}
		}
		tick.Stop()
		t.Close()
	}
}

func tunnelLog(format string, args ...any) {
	fmt.Printf("%s %s\n", time.Now().UTC().Format(time.RFC3339), fmt.Sprintf(format, args...))
}

// watchState polls the lifecycle state every 10 s and runs one heartbeat when it changes, so the
// portal drains the garage before a redeploy stops the runtime (vLLM Panel waits ≥ 15 s).
func watchState(ctx context.Context, logf func(string, ...any)) {
	last := stateKey(time.Now())
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if k := stateKey(time.Now()); k != last {
				logf("state %s → %s: heartbeat now", last, k)
				last = k
				cmd := exec.CommandContext(ctx, service.BinaryPath(), "run", "--once")
				cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
				_ = cmd.Run()
			}
		}
	}
}
