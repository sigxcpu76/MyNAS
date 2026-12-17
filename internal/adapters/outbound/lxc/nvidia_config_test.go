package lxc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRefreshNvidiaGpuConfig_UpdatesDriftedMajors(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config")
	initial := `# NaN LXC Container Configuration
lxc.uts.name = arch-linux

# GPU Passthrough (DRM & NVIDIA)
lxc.cgroup2.devices.allow = c 226:* rwm
lxc.cgroup2.devices.allow = c 195:* rwm
lxc.cgroup2.devices.allow = c 234:* rwm
lxc.cgroup2.devices.allow = c 235:* rwm
lxc.cgroup2.devices.allow = c 509:* rwm
lxc.cgroup2.devices.allow = c 510:* rwm
lxc.cgroup2.devices.allow = c 511:* rwm
lxc.mount.entry = /dev/nvidiactl dev/nvidiactl none bind,optional,create=file 0 0
lxc.mount.entry = /dev/nvidia-uvm dev/nvidia-uvm none bind,optional,create=file 0 0

# Custom Configuration
lxc.cgroup2.devices.allow = c 10:200 rwm
`
	if err := os.WriteFile(cfgPath, []byte(initial), 0644); err != nil {
		t.Fatalf("write initial config: %v", err)
	}

	procDevices := `Character devices:
195 nvidia
195 nvidia-modeset
195 nvidiactl
505 nvidia-uvm
506 nvidia-nvswitch
507 nvidia-nvlink
508 nvidia-caps
509 nvidia-caps-imex-channels
`

	if err := refreshNvidiaGpuConfig(cfgPath, procDevices); err != nil {
		t.Fatalf("refreshNvidiaGpuConfig failed: %v", err)
	}

	gotBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read updated config: %v", err)
	}
	got := string(gotBytes)

	for _, want := range []string{
		"lxc.cgroup2.devices.allow = c 226:* rwm",
		"lxc.cgroup2.devices.allow = c 195:* rwm",
		"lxc.cgroup2.devices.allow = c 234:* rwm",
		"lxc.cgroup2.devices.allow = c 235:* rwm",
		"lxc.cgroup2.devices.allow = c 505:* rwm",
		"lxc.cgroup2.devices.allow = c 506:* rwm",
		"lxc.cgroup2.devices.allow = c 507:* rwm",
		"lxc.cgroup2.devices.allow = c 508:* rwm",
		"lxc.cgroup2.devices.allow = c 509:* rwm",
		"lxc.cgroup2.devices.allow = c 10:200 rwm",
		"lxc.mount.entry = /dev/nvidia-uvm dev/nvidia-uvm none bind,optional,create=file 0 0",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("updated config missing %q\nfull config:\n%s", want, got)
		}
	}

	for _, unwanted := range []string{
		"lxc.cgroup2.devices.allow = c 510:* rwm",
		"lxc.cgroup2.devices.allow = c 511:* rwm",
	} {
		if strings.Contains(got, unwanted) {
			t.Errorf("updated config should not contain stale %q\nfull config:\n%s", unwanted, got)
		}
	}
}

func TestParsePreservedLxcConfig_DropsStaleGpuMajors(t *testing.T) {
	raw := `# GPU Passthrough (DRM & NVIDIA)
lxc.cgroup2.devices.allow = c 226:* rwm
lxc.cgroup2.devices.allow = c 195:* rwm
lxc.cgroup2.devices.allow = c 510:* rwm
lxc.cgroup2.devices.allow = c 511:* rwm
lxc.mount.entry = /dev/nvidia-uvm dev/nvidia-uvm none bind,optional,create=file 0 0

# Tailscale TUN
lxc.cgroup2.devices.allow = c 10:200 rwm
`
	preserved := parsePreservedLxcConfig([]byte(raw))
	joined := strings.Join(preserved.customLines, "\n")

	if strings.Contains(joined, "510:*") || strings.Contains(joined, "511:*") {
		t.Errorf("stale GPU majors leaked into customLines:\n%s", joined)
	}
	if !strings.Contains(joined, "lxc.cgroup2.devices.allow = c 10:200 rwm") {
		t.Errorf("custom TUN device allow was lost:\n%s", joined)
	}
}
