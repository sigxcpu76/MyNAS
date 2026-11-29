package kvm

import (
	"context"
	"encoding/xml"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sigxcpu/nas/internal/domain"
)

func TestNormalizeMachineTypeForLibvirt(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"i440fx", "pc"},
		{"pc-i440fx", "pc"},
		{"pc", "pc"},
		{"q35", "q35"},
		{"pc-q35", "q35"},
		{"pc-q35-7.2", "q35"},
		{"", "pc"},
		{"unknown-custom", "unknown-custom"},
	}

	for _, tc := range tests {
		got := normalizeMachineTypeForLibvirt(tc.input)
		if got != tc.expected {
			t.Errorf("normalizeMachineTypeForLibvirt(%q) = %q, expected %q", tc.input, got, tc.expected)
		}
	}
}

func TestMemoryXMLToMiB(t *testing.T) {
	tests := []struct {
		m        memoryXML
		expected int64
	}{
		{memoryXML{Unit: "MiB", Value: 2048}, 2048},
		{memoryXML{Unit: "mib", Value: 1024}, 1024},
		{memoryXML{Unit: "GiB", Value: 4}, 4096},
		{memoryXML{Unit: "gib", Value: 2}, 2048},
		{memoryXML{Unit: "KiB", Value: 1048576}, 1024},
		{memoryXML{Unit: "bytes", Value: 1073741824}, 1024},
		{memoryXML{Unit: "", Value: 2097152}, 2048}, // Libvirt default is KiB
	}

	for _, tc := range tests {
		got := tc.m.ToMiB()
		if got != tc.expected {
			t.Errorf("memoryXML{%s, %d}.ToMiB() = %d, expected %d", tc.m.Unit, tc.m.Value, got, tc.expected)
		}
	}
}

func TestBuildDomainXML_BasicAndDisks(t *testing.T) {
	vm := domain.VirtualMachine{
		ID:          "vm-test-101",
		VMName:      "Production Database",
		Description: "Main Postgres Instance",
		UUID:        "550e8400-e29b-41d4-a716-446655440000",
		MemoryMiB:   4096,
		VCPUs:       4,
		Sockets:     2,
		Cores:       2,
		MachineType: "q35",
		BiosType:    "ovmf",
		Disks: []domain.VirtualMachineDisk{
			{
				ID:        "sda",
				Bus:       "scsi",
				DiskPath:  "/dev/zvol/tank/vms/vm-test-101-os",
				CacheMode: "none",
				Discard:   true,
			},
			{
				ID:        "vda",
				Bus:       "virtio",
				DiskPath:  "/mnt/tank/vms/vm-test-101/data.qcow2",
				CacheMode: "writeback",
				Discard:   false,
			},
		},
		CdromIsoImage: "/mnt/tank/isos/debian-12.iso",
	}

	xmlStr := buildDomainXML(vm)

	if !strings.Contains(xmlStr, "<name>vm-test-101</name>") {
		t.Errorf("expected VM name in XML, got:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "<uuid>550e8400-e29b-41d4-a716-446655440000</uuid>") {
		t.Errorf("expected UUID in XML")
	}
	if !strings.Contains(xmlStr, "<description>Main Postgres Instance</description>") {
		t.Errorf("expected description in XML")
	}
	if !strings.Contains(xmlStr, "<memory unit='MiB'>4096</memory>") {
		t.Errorf("expected memory 4096 in XML")
	}
	if !strings.Contains(xmlStr, "<vcpu placement='static'>4</vcpu>") {
		t.Errorf("expected vcpu 4 in XML")
	}
	if !strings.Contains(xmlStr, "topology sockets='2' cores='2' threads='1'") {
		t.Errorf("expected CPU topology sockets=2 cores=2 in XML")
	}
	if !strings.Contains(xmlStr, "firmware='efi'") {
		t.Errorf("expected EFI firmware for ovmf bios in XML")
	}
	if !strings.Contains(xmlStr, "machine='q35'") {
		t.Errorf("expected machine type q35 in XML")
	}
	var parsed domainXML
	if err := xml.Unmarshal([]byte(xmlStr), &parsed); err != nil {
		t.Fatalf("failed to parse generated domain XML: %v", err)
	}
	if got := extractBootOrderFromDomainXML(parsed); got != "hd,cdrom" {
		t.Errorf("expected boot order hd,cdrom via per-device boot elements, got %q", got)
	}
	if !strings.Contains(xmlStr, "<boot order='1'/>") {
		t.Errorf("expected per-device boot order 1 in XML")
	}
	if !strings.Contains(xmlStr, "<target dev='sdb' bus='sata'/>") {
		t.Errorf("expected SATA CD-ROM on controller 0 (sdb) in XML, got:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "bus='scsi'") {
		t.Errorf("expected scsi bus for disk in XML")
	}
	if !strings.Contains(xmlStr, "discard='unmap'") {
		t.Errorf("expected discard=unmap for sda")
	}
	if !strings.Contains(xmlStr, "type='qcow2'") {
		t.Errorf("expected driver type qcow2 for data disk")
	}
	if !strings.Contains(xmlStr, "<input type='tablet' bus='usb'/>") {
		t.Errorf("expected usb tablet input device for absolute cursor tracking in XML")
	}
}

func TestBuildDomainXML_MultipleCdroms(t *testing.T) {
	vm := domain.VirtualMachine{
		ID:     "win-vm",
		VMName: "Windows VM with VirtIO Driver CD",
		VCPUs:  4,
		Cdroms: []domain.VirtualMachineCdrom{
			{
				ID:      "sdz",
				Bus:     "sata",
				IsoPath: "/mnt/fast/isos/win10.iso",
			},
			{
				ID:      "sdy",
				Bus:     "sata",
				IsoPath: "/mnt/fast/isos/virtio-win.iso",
			},
			{
				ID:      "sdx",
				Bus:     "sata",
				IsoPath: "", // empty tray
			},
		},
	}

	xmlStr := buildDomainXML(vm)

	if !strings.Contains(xmlStr, "<source file='/mnt/fast/isos/win10.iso'/>") {
		t.Errorf("expected win10.iso in XML")
	}
	if !strings.Contains(xmlStr, "<target dev='sdz' bus='sata'/>") {
		t.Errorf("expected sdz target in XML")
	}
	if !strings.Contains(xmlStr, "<source file='/mnt/fast/isos/virtio-win.iso'/>") {
		t.Errorf("expected virtio-win.iso in XML")
	}
	if !strings.Contains(xmlStr, "<target dev='sdy' bus='sata'/>") {
		t.Errorf("expected sdy target in XML")
	}
	if !strings.Contains(xmlStr, "<target dev='sdx' bus='sata'/>") {
		t.Errorf("expected sdx target in XML")
	}
}

func TestParseBootOrder(t *testing.T) {
	tests := []struct {
		input    string
		hasCdrom bool
		expected []string
	}{
		{"", false, []string{"hd"}},
		{"", true, []string{"hd", "cdrom"}},
		{"cdrom,hd", true, []string{"cdrom", "hd"}},
		{"hd,cdrom,network", true, []string{"hd", "cdrom", "network"}},
		{"network,hd", false, []string{"network", "hd"}},
		{"order=scsi0;ide2;net0", true, []string{"hd", "cdrom", "network"}},
	}

	for _, tc := range tests {
		got := parseBootOrder(tc.input, tc.hasCdrom)
		if len(got) != len(tc.expected) {
			t.Errorf("parseBootOrder(%q, %v) = %v, expected %v", tc.input, tc.hasCdrom, got, tc.expected)
			continue
		}
		for i := range got {
			if got[i] != tc.expected[i] {
				t.Errorf("parseBootOrder(%q, %v)[%d] = %q, expected %q", tc.input, tc.hasCdrom, i, got[i], tc.expected[i])
			}
		}
	}
}

func TestBuildDomainXML_BootOrder(t *testing.T) {
	vm := domain.VirtualMachine{
		ID:        "vm-bootorder",
		MemoryMiB: 1024,
		VCPUs:     1,
		BiosType:  "ovmf",
		BootOrder: "cdrom,hd,network",
		Disks: []domain.VirtualMachineDisk{
			{ID: "sda", Bus: "scsi", DiskPath: "/mnt/tank/vms/vm-bootorder.raw"},
		},
		Cdroms: []domain.VirtualMachineCdrom{
			{Bus: "sata", IsoPath: "/mnt/tank/isos/debian.iso"},
		},
		NetworkIfaces: []domain.VirtualMachineNetworkInterface{
			{ID: "net0", Model: "virtio", Bridge: "br0"},
		},
	}
	xmlStr := buildDomainXML(vm)

	// Per-device boot order must be used (required by OVMF/UEFI and supported by SeaBIOS)
	// and must not be mixed with <os><boot dev='...'/></os>.
	if strings.Contains(xmlStr, "<boot dev=") {
		t.Fatalf("expected per-device boot order without legacy <os><boot dev=.../>, got:\n%s", xmlStr)
	}

	var doc domainXML
	if err := xml.Unmarshal([]byte(xmlStr), &doc); err != nil {
		t.Fatalf("failed to parse generated domain XML: %v", err)
	}
	if len(doc.Devices.Disks) != 2 {
		t.Fatalf("expected 2 disks (1 hd + 1 cdrom), got %d", len(doc.Devices.Disks))
	}
	if doc.Devices.Disks[0].Device != "disk" || doc.Devices.Disks[0].Boot.Order != 2 {
		t.Errorf("expected hard disk boot order 2, got device=%q order=%d", doc.Devices.Disks[0].Device, doc.Devices.Disks[0].Boot.Order)
	}
	if doc.Devices.Disks[1].Device != "cdrom" || doc.Devices.Disks[1].Boot.Order != 1 {
		t.Errorf("expected cdrom boot order 1, got device=%q order=%d", doc.Devices.Disks[1].Device, doc.Devices.Disks[1].Boot.Order)
	}
	if len(doc.Devices.Interfaces) != 1 || doc.Devices.Interfaces[0].Boot.Order != 3 {
		t.Errorf("expected interface boot order 3, got %+v", doc.Devices.Interfaces)
	}
	if got := extractBootOrderFromDomainXML(doc); got != "cdrom,hd,network" {
		t.Errorf("extractBootOrderFromDomainXML() = %q, expected %q", got, "cdrom,hd,network")
	}
}

func TestBuildDomainXML_SataCdromController0(t *testing.T) {
	vm := domain.VirtualMachine{
		ID:          "vm-sata-cdrom",
		MemoryMiB:   2048,
		VCPUs:       2,
		MachineType: "q35",
		BiosType:    "ovmf",
		BootOrder:   "cdrom,hd",
		Disks: []domain.VirtualMachineDisk{
			{ID: "sda", Bus: "scsi", DiskPath: "/mnt/tank/vms/vm-sata-cdrom.raw"},
		},
		Cdroms: []domain.VirtualMachineCdrom{
			{Bus: "sata", IsoPath: "/mnt/tank/isos/win11.iso"},
			{Bus: "sata", IsoPath: "/mnt/tank/isos/virtio-win.iso"},
		},
	}
	xmlStr := buildDomainXML(vm)

	if strings.Contains(xmlStr, "dev='sdz'") || strings.Contains(xmlStr, "dev='sdy'") {
		t.Fatalf("SATA CD-ROMs must not default to sdz/sdy (spawns 5 AHCI controllers), got:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "<target dev='sdb' bus='sata'/>") {
		t.Errorf("expected first SATA CD-ROM on controller 0 (sdb), got:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "<target dev='sdc' bus='sata'/>") {
		t.Errorf("expected second SATA CD-ROM on controller 0 (sdc), got:\n%s", xmlStr)
	}
}

func TestBootOrderToHMP(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"", "cd"},
		{"hd,cdrom", "cd"},
		{"cdrom,hd", "dc"},
		{"hd", "c"},
		{"cdrom", "d"},
		{"network,hd", "nc"},
		{"network,hd,cdrom", "ncd"},
		{"order=scsi0;ide2;net0", "cdn"},
	}

	for _, tc := range tests {
		actual := bootOrderToHMP(tc.input)
		if actual != tc.expected {
			t.Errorf("bootOrderToHMP(%q) = %q, expected %q", tc.input, actual, tc.expected)
		}
	}
}

func TestParseVirshEventLine(t *testing.T) {
	tests := []struct {
		line             string
		expectNil        bool
		expectedTopic    string
		expectedAction   string
		expectedResource string
		expectedMessage  string
	}{
		{
			line:             "event 'lifecycle' for domain mynas: Started Booted",
			expectNil:        false,
			expectedTopic:    "kvm",
			expectedAction:   "lifecycle",
			expectedResource: "virtualMachines/mynas",
			expectedMessage:  "Started Booted",
		},
		{
			line:             "event 'reboot' for domain mynas",
			expectNil:        false,
			expectedTopic:    "kvm",
			expectedAction:   "reboot",
			expectedResource: "virtualMachines/mynas",
			expectedMessage:  "",
		},
		{
			line:             "event 'agent-lifecycle' for domain win10: State changed to 1",
			expectNil:        false,
			expectedTopic:    "kvm",
			expectedAction:   "agent-lifecycle",
			expectedResource: "virtualMachines/win10",
			expectedMessage:  "State changed to 1",
		},
		{
			line:      "random unformatted log output",
			expectNil: true,
		},
	}

	for _, tc := range tests {
		evt := parseVirshEventLine(tc.line)
		if tc.expectNil {
			if evt != nil {
				t.Errorf("expected nil for line %q, got %+v", tc.line, evt)
			}
			continue
		}
		if evt == nil {
			t.Fatalf("expected event for line %q, got nil", tc.line)
		}
		if evt.Topic != tc.expectedTopic {
			t.Errorf("expected Topic %q, got %q", tc.expectedTopic, evt.Topic)
		}
		if evt.Action != tc.expectedAction {
			t.Errorf("expected Action %q, got %q", tc.expectedAction, evt.Action)
		}
		if evt.Resource != tc.expectedResource {
			t.Errorf("expected Resource %q, got %q", tc.expectedResource, evt.Resource)
		}
		if evt.Message != tc.expectedMessage {
			t.Errorf("expected Message %q, got %q", tc.expectedMessage, evt.Message)
		}
	}
}

func TestBuildDomainXML_MachineTypeAndCPUMode(t *testing.T) {
	vm := domain.VirtualMachine{
		ID:          "vm-test-i440fx",
		MemoryMiB:   1024,
		VCPUs:       1,
		MachineType: "i440fx",
		CPUType:     "Nehalem",
	}

	xmlStr := buildDomainXML(vm)
	if !strings.Contains(xmlStr, "machine='pc'") {
		t.Errorf("expected machine='pc', got:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "cpu mode='custom'") {
		t.Errorf("expected cpu mode='custom', got:\n%s", xmlStr)
	}
	if !strings.Contains(xmlStr, "<model fallback='allow'>Nehalem</model>") {
		t.Errorf("expected model Nehalem, got:\n%s", xmlStr)
	}
}

func TestDomainXML_UnmarshalParsing(t *testing.T) {
	rawXML := `
<domain type='kvm' id='42'>
  <name>nasctl-test-vm</name>
  <uuid>b32f228b-b8f4-4dfc-9b55-667dbf5d88f1</uuid>
  <description>Test VM</description>
  <memory unit='KiB'>2097152</memory>
  <currentMemory unit='KiB'>2097152</currentMemory>
  <vcpu placement='static'>2</vcpu>
  <os firmware='efi'>
    <type arch='x86_64' machine='pc-q35-7.2'>hvm</type>
  </os>
  <devices>
    <disk type='file' device='disk'>
      <driver name='qemu' type='raw' cache='none' discard='unmap'/>
      <source file='/mnt/tank/vms/test.raw'/>
      <target dev='sda' bus='scsi'/>
    </disk>
    <disk type='file' device='cdrom'>
      <driver name='qemu' type='raw'/>
      <source file='/mnt/tank/isos/alpine.iso'/>
      <target dev='sdz' bus='sata'/>
    </disk>
    <interface type='bridge'>
      <mac address='52:54:00:12:34:56'/>
      <source bridge='br0'/>
      <model type='virtio'/>
      <vlan>
        <tag id='20'/>
      </vlan>
    </interface>
    <graphics type='vnc' port='5901'/>
  </devices>
</domain>
`
	var d domainXML
	err := xml.Unmarshal([]byte(rawXML), &d)
	if err != nil {
		t.Fatalf("xml.Unmarshal failed: %v", err)
	}

	if d.Name != "nasctl-test-vm" {
		t.Errorf("expected name nasctl-test-vm, got %s", d.Name)
	}
	if d.Memory.ToMiB() != 2048 {
		t.Errorf("expected memory 2048 MiB, got %d", d.Memory.ToMiB())
	}
	if d.OS.Firmware != "efi" {
		t.Errorf("expected firmware efi, got %s", d.OS.Firmware)
	}
	if len(d.Devices.Disks) != 2 {
		t.Fatalf("expected 2 disks, got %d", len(d.Devices.Disks))
	}
	if d.Devices.Disks[0].Target.Bus != "scsi" {
		t.Errorf("expected bus scsi, got %s", d.Devices.Disks[0].Target.Bus)
	}
	if len(d.Devices.Interfaces) != 1 {
		t.Fatalf("expected 1 interface, got %d", len(d.Devices.Interfaces))
	}
	if d.Devices.Interfaces[0].Vlan.Tag.ID != 20 {
		t.Errorf("expected vlan tag 20, got %d", d.Devices.Interfaces[0].Vlan.Tag.ID)
	}
	if d.Devices.Interfaces[0].Mac.Address != "52:54:00:12:34:56" {
		t.Errorf("expected mac address 52:54:00:12:34:56, got %s", d.Devices.Interfaces[0].Mac.Address)
	}
}

func TestResolveHostNetworkTarget_NonRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("skipping non-root check when running as root")
	}
	netType, dev := resolveHostNetworkTarget("br0")
	if netType != "user" || dev != "" {
		t.Errorf("expected (user, ''), got (%s, %s)", netType, dev)
	}
}

// Live integration test: strictly opt-in and root-only to prevent polkit authentication popups.
func TestLiveLibvirtDomainLifecycle_OptInOnly(t *testing.T) {
	if os.Getenv("NASCTL_TEST_REAL_LIBVIRT") != "1" || os.Geteuid() != 0 {
		t.Skip("skipping live libvirt daemon test (requires root privileges and NASCTL_TEST_REAL_LIBVIRT=1)")
	}

	ctx := context.Background()
	tempDir := t.TempDir()
	adapter := NewAdapterWithStateDir(tempDir)

	if _, err := adapter.ListVMs(ctx); err != nil {
		t.Skipf("virsh/libvirt not available on this host: %v", err)
	}

	vmID := "nasctl-ci-test-vm"
	diskPath := tempDir + "/ci-test.raw"

	vm, err := adapter.CreateVM(ctx, domain.VirtualMachine{
		ID:        vmID,
		VMName:    "NASCTL Real Test VM",
		MemoryMiB: 256,
		VCPUs:     1,
		Disks: []domain.VirtualMachineDisk{
			{
				ID:        "sda",
				Bus:       "scsi",
				DiskPath:  diskPath,
				SizeBytes: 10 * 1024 * 1024,
			},
		},
	})
	if err != nil {
		t.Fatalf("Failed to create real VM: %v", err)
	}
	defer func() {
		_ = adapter.DeleteVM(ctx, vmID)
		_ = os.Remove(diskPath)
	}()

	if vm.ID != vmID {
		t.Errorf("expected ID %s, got %s", vmID, vm.ID)
	}
	stopped, err := adapter.StopVM(ctx, vmID, true)
	if err != nil || stopped.State != "STOPPED" {
		t.Errorf("StopVM failed: state=%v, err=%v", stopped, err)
	}
}

func TestParseDomstatsOutput(t *testing.T) {
	rawOutput := `Domain: 'debian-server'
  cpu.time=10531595765000
  cpu.user=8022844783000
  cpu.system=2508750982000
  balloon.current=4194304
  balloon.maximum=4194304
  balloon.rss=1399788
  net.count=1
  net.0.name=vnet16
  net.0.rx.bytes=285163872
  net.0.tx.bytes=2153970

Domain: 'windows-10'
  cpu.time=105650000000
  cpu.user=64890000000
  cpu.system=40760000000
  balloon.current=16777216
  balloon.maximum=16777216
`
	stats := parseDomstatsOutput(rawOutput)
	if len(stats) != 2 {
		t.Fatalf("expected 2 domains parsed, got %d", len(stats))
	}

	deb, ok := stats["debian-server"]
	if !ok {
		t.Fatalf("expected debian-server in parsed stats")
	}
	if !deb.hasCPU || deb.cpuNs != 10531595765000 {
		t.Errorf("expected cpu.time=10531595765000, got %d (hasCPU=%v)", deb.cpuNs, deb.hasCPU)
	}
	if !deb.hasRSS || deb.rssKiB != 1399788 {
		t.Errorf("expected balloon.rss=1399788, got %d (hasRSS=%v)", deb.rssKiB, deb.hasRSS)
	}
	expectedMemMiB := int64(1399788 / 1024)
	if int64(deb.rssKiB/1024) != expectedMemMiB {
		t.Errorf("expected memMiB %d, got %d", expectedMemMiB, deb.rssKiB/1024)
	}
	if !deb.hasNet || deb.netRxBytes != 285163872 || deb.netTxBytes != 2153970 {
		t.Errorf("expected netRx=285163872 netTx=2153970, got rx=%d tx=%d (hasNet=%v)", deb.netRxBytes, deb.netTxBytes, deb.hasNet)
	}

	win, ok := stats["windows-10"]
	if !ok {
		t.Fatalf("expected windows-10 in parsed stats")
	}
	if !win.hasCPU || win.cpuNs != 105650000000 {
		t.Errorf("expected windows-10 cpu.time=105650000000, got %d", win.cpuNs)
	}
	if win.hasRSS {
		t.Errorf("windows-10 has no balloon.rss, expected hasRSS=false")
	}
}

func TestBuildDomainXML_EscapesSpecialCharacters(t *testing.T) {
	vm := domain.VirtualMachine{
		ID:          "vm-xml-escape",
		VMName:      "Escape Test",
		Description: "Test </description><hostdev/><description> & 'quotes' \"double\"",
		OSVariant:   "debian12' evil='1",
		MemoryMiB:   2048,
		VCPUs:       2,
		QemuCommandlineArgs: []string{
			"-smbios",
			"type=1,product=My'NAS<Box>&Co",
		},
	}

	xmlStr := buildDomainXML(vm)
	var parsed domainXML
	if err := xml.Unmarshal([]byte(xmlStr), &parsed); err != nil {
		t.Fatalf("generated domain XML is malformed after escaping: %v\nXML:\n%s", err, xmlStr)
	}
	if parsed.Description != vm.Description {
		t.Errorf("round-trip description mismatch: got %q, want %q", parsed.Description, vm.Description)
	}
	if strings.Contains(xmlStr, "<hostdev/>") {
		t.Fatalf("injected <hostdev/> tag survived in domain XML:\n%s", xmlStr)
	}
}

func TestOpenConsole_UsesVMIDAndPrunesExpiredTickets(t *testing.T) {
	ctx := context.Background()
	a := NewAdapterWithStateDir(t.TempDir())
	a.vms["prod-db-01"] = domain.VirtualMachine{
		ID:      "prod-db-01",
		VMName:  "Production Database 01",
		State:   "RUNNING",
		VNCPort: 5901,
	}
	// Seed an expired ticket to verify pruning
	a.tickets["expired-token"] = consoleTicket{
		VMID:      "prod-db-01",
		Token:     "expired-token",
		ExpiresAt: time.Now().UTC().Add(-time.Minute),
	}

	sess, err := a.OpenConsole(ctx, "prod-db-01")
	if err != nil {
		t.Fatalf("OpenConsole failed: %v", err)
	}
	if sess.VMName != "prod-db-01" {
		t.Errorf("expected session VMName to be VM ID 'prod-db-01', got %q", sess.VMName)
	}
	wantPrefix := "/ws/novnc/prod-db-01?token="
	if !strings.HasPrefix(sess.WebsocketURL, wantPrefix) {
		t.Errorf("expected WebsocketURL prefix %q, got %q", wantPrefix, sess.WebsocketURL)
	}
	if _, exists := a.tickets["expired-token"]; exists {
		t.Errorf("expected expired console ticket to be pruned during OpenConsole")
	}
	if _, err := a.ValidateConsoleToken(ctx, "prod-db-01", sess.Token); err != nil {
		t.Errorf("ValidateConsoleToken failed for freshly minted token: %v", err)
	}
}

