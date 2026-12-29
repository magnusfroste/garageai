//go:build !windows

package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"

	"github.com/magnusfroste/garageai/cli/internal/runnerfit"
	"github.com/magnusfroste/garageai/cli/internal/service"
	"github.com/magnusfroste/garageai/cli/internal/tunnel"
)

// The real thing, with real accounts and a real service: only in CI, as root
// (GARAGEAI_UNPRIVILEGED_TEST=1). It adds accounts and a Runner service to the machine it runs on.
func e2e(t *testing.T) {
	t.Helper()
	if os.Getenv("GARAGEAI_UNPRIVILEGED_TEST") != "1" || os.Geteuid() != 0 {
		t.Skip("needs root and GARAGEAI_UNPRIVILEGED_TEST=1")
	}
}

// TestMain lets the test binary be the network half, as Door's own binary is.
func TestMain(m *testing.M) {
	if len(os.Args) > 2 && os.Args[1] == "tunnel" && os.Args[2] == networkArg {
		os.Exit(networkCmd())
	}
	os.Exit(m.Run())
}

func userOf(t *testing.T, pattern string) string {
	t.Helper()
	out, _ := exec.Command("ps", "-axo", "user=,command=").Output()
	if runtime.GOOS == "linux" {
		out, _ = exec.Command("ps", "-eo", "user:32=,args=").Output()
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, pattern) {
			return strings.Fields(l)[0]
		}
	}
	t.Fatalf("no process %q in:\n%s", pattern, out)
	return ""
}

func cannotRead(t *testing.T, account, path string) {
	t.Helper()
	uid, gid, err := service.EnsureAccount(account)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/cat", path)
	cmd.Dir = "/"
	service.RunAs(cmd, uid, gid)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "ermission denied") {
		t.Errorf("%s could read %s, or failed otherwise: %v %s", account, path, err, out)
	}
}

func TestE2ERunnerLeavesRoot(t *testing.T) {
	e2e(t)
	if runnerfit.Asset(runtime.GOOS, runtime.GOARCH) == "" {
		t.Skip("no Runner build for this machine")
	}
	bin := service.RunnerPath()
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	base := "https://github.com/Joakimpalm-Zen/xyntetik-runner/releases/download/" + runnerfit.Version
	if err := downloadAsset(base, runnerfit.Asset(runtime.GOOS, runtime.GOARCH), bin, 512<<20); err != nil {
		t.Fatal(err)
	}
	root := service.RunnerSettings{Model: "bartowski/SmolLM2-135M-Instruct-GGUF:SmolLM2-135M-Instruct-Q8_0", Port: 8123, Context: 2048}
	defer service.RemoveRunner()
	if err := service.InstallRunner(bin, root); err != nil { // as Door set it up until now
		t.Fatal(err)
	}
	if !waitRunner(root.Port, 4*time.Minute) {
		t.Fatal("Runner as root does not answer")
	}
	if u := userOf(t, bin+" -hf"); u != "root" {
		t.Fatalf("runs as %s, want root to start with", u)
	}
	before := runnerSpeed(root.Port)
	after, err := confineRunner(root, before*0.5) // CI machines vary; the floor itself is tested below
	t.Logf("tokens/s: %.1f as root, %.1f as %s", before, after, service.RunnerAccount())
	if err != nil {
		t.Fatal(err)
	}
	if u := userOf(t, bin+" -hf"); u != service.RunnerAccount() {
		t.Errorf("runs as %s, want %s", u, service.RunnerAccount())
	}
	if s, ok := service.RunnerConfig(); !ok || !s.Confined || s.Model != root.Model {
		t.Errorf("settings %+v %v", s, ok)
	}

	secret := filepath.Join("/etc", "garageai-e2e-secret")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(secret)
	cannotRead(t, service.RunnerAccount(), secret)
	cannotRead(t, service.TunnelAccount(), secret)

	// Slower than the floor: back to root, serving.
	s, _ := service.RunnerConfig()
	s.Confined = false
	if _, err := confineRunner(s, 1e9); err == nil {
		t.Fatal("a Runner that got slower was kept")
	} else {
		t.Log("as it should:", err)
	}
	if !waitRunner(root.Port, time.Minute) || userOf(t, bin+" -hf") != "root" {
		t.Error("Runner is not back as root")
	}

	// uninstall --purge: no program, models or account left.
	service.RemoveRunner()
	if err := service.Purge(); err != nil {
		t.Error("purge:", err)
	}
	for _, p := range []string{bin, service.RunnerHome()} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s is left after a purge (%v)", p, err)
		}
	}
	// The system may remember an account for a moment after it is gone.
	t0 := time.Now()
	_, err = user.Lookup(service.RunnerAccount())
	for ; err == nil && time.Since(t0) < 30*time.Second; _, err = user.Lookup(service.RunnerAccount()) {
		time.Sleep(500 * time.Millisecond)
	}
	if err == nil {
		t.Errorf("the account %s is left after a purge", service.RunnerAccount())
		if runtime.GOOS == "darwin" {
			rec, _ := exec.Command("dscl", ".", "-read", "/Users/"+service.RunnerAccount()).CombinedOutput()
			procs, _ := exec.Command("ps", "-U", service.RunnerAccount(), "-o", "pid,command").CombinedOutput()
			t.Logf("directory record:\n%s\nits processes:\n%s", rec, procs)
		}
	} else {
		t.Logf("the account was gone after %v", time.Since(t0).Round(100*time.Millisecond))
	}
}

func TestE2ETunnelNetworkHalf(t *testing.T) {
	e2e(t)
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"data":[{"id":"qwen3:4b"}]}`)
	}))
	defer rt.Close()
	_, p, _ := net.SplitHostPort(strings.TrimPrefix(rt.URL, "http://"))
	port, _ := strconv.Atoi(p)

	garagePriv, garagePub, _ := tunnel.GenerateKey()
	hubPriv, hubPub, _ := tunnel.GenerateKey()
	hx := func(k string) string { b, _ := base64.StdEncoding.DecodeString(k); return hex.EncodeToString(b) }
	dev, tnet, hubPort := hubDevice(t, hx(hubPriv), hx(garagePub))
	defer dev.Close()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan bool)
	n := network{Key: garagePriv, HubPublicKey: hubPub, HubEndpoint: "127.0.0.1:" + strconv.Itoa(hubPort), Address: netip.MustParseAddr("10.66.0.2"), Port: port}
	go func() { done <- runConfined(ctx, n, t.Logf) }()

	secret := "/etc/garageai-e2e-tunnel-secret"
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(secret)
	cannotRead(t, service.TunnelAccount(), secret)

	client := &http.Client{Transport: &http.Transport{DialContext: tnet.DialContext, DisableKeepAlives: true}, Timeout: time.Second}
	answers := func() bool {
		for i := 0; i < 100; i++ {
			if r, err := client.Get(fmt.Sprintf("http://10.66.0.2:%d/v1/models", port)); err == nil {
				r.Body.Close()
				return r.StatusCode == 200
			}
			time.Sleep(200 * time.Millisecond)
		}
		return false
	}
	if !answers() {
		cancel()
		t.Fatal("no answer through the tunnel")
	}
	if u := userOf(t, "tunnel "+networkArg); u != service.TunnelAccount() {
		t.Errorf("the network half runs as %s, want %s", u, service.TunnelAccount())
	}
	// Killed, it comes back, and still without rights.
	_ = exec.Command("pkill", "-9", "-f", "tunnel "+networkArg).Run()
	time.Sleep(3 * time.Second)
	if !answers() {
		t.Error("no answer after the network half was killed")
	}
	if u := userOf(t, "tunnel "+networkArg); u != service.TunnelAccount() {
		t.Errorf("after a restart it runs as %s", u)
	}
	cancel()
	select {
	case ok := <-done:
		if !ok {
			t.Error("the tunnel fell back to root")
		}
	case <-time.After(10 * time.Second):
		t.Error("the network half does not stop")
	}
	if err := service.RemoveAccount(service.TunnelAccount()); err != nil {
		t.Error("remove the account:", err)
	}
	if out, err := exec.Command("id", service.TunnelAccount()).CombinedOutput(); err == nil {
		t.Errorf("the account is still there: %s", out)
	}
}

func hubDevice(t *testing.T, privHex, garageHex string) (*device.Device, *netstack.Net, int) {
	t.Helper()
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.LocalAddr().(*net.UDPAddr).Port
	l.Close()
	tun, tnet, err := netstack.CreateNetTUN([]netip.Addr{tunnel.HubAddress}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	dev := device.NewDevice(tun, conn.NewDefaultBind(), device.NewLogger(device.LogLevelSilent, ""))
	if err := dev.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=10.66.0.2/32\n", privHex, port, garageHex)); err != nil {
		t.Fatal(err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	return dev, tnet, port
}
