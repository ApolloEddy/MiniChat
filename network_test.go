package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
)

func TestNetworkManagerLifecycle(t *testing.T) {
	dataDir := t.TempDir()
	scriptsDir := t.TempDir()
	for _, name := range []string{
		"Detect-Network.ps1", "Configure-Network.ps1", "Get-NetworkStatus.ps1",
		"Repair-Network.ps1", "Restore-Network.ps1",
	} {
		if err := os.WriteFile(filepath.Join(scriptsDir, name), []byte("# test"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	var callsMu sync.Mutex
	var calls []string
	runner := func(_ context.Context, script string, _ ...string) ([]byte, error) {
		name := filepath.Base(script)
		callsMu.Lock()
		calls = append(calls, name)
		callsMu.Unlock()
		switch name {
		case "Detect-Network.ps1":
			return []byte(`{"Recommended":"以太网 2","Adapters":[{"Name":"以太网 2","Description":"USB GbE","Status":"Up","Safe":true,"IsUsb":true}]}`), nil
		case "Configure-Network.ps1":
			return []byte(`{"Adapter":"以太网 2","Address":"10.66.0.1","BackupPath":"C:\\MiniChat\\backup.json"}`), nil
		case "Get-NetworkStatus.ps1":
			return []byte(`{"AdapterName":"以太网 2","AdapterFound":true,"AdapterUp":true,"AddressConfigured":true,"DirectRouteConfigured":true,"TeamDefaultGatewayEmpty":true,"ExternalDefaultGatewayFound":true,"FirewallReady":true,"ForwardingDisabled":true,"BridgeDisabled":true,"IcsDisabled":true,"SubnetConflictFree":true,"DnsEmpty":true,"Healthy":true,"CanRepair":true,"Message":"正常"}`), nil
		case "Repair-Network.ps1":
			return []byte(`{"Repaired":true}`), nil
		case "Restore-Network.ps1":
			return []byte(`{"Restored":true}`), nil
		default:
			t.Fatalf("unexpected script: %s", name)
			return nil, nil
		}
	}

	manager, err := newNetworkManager(dataDir, scriptsDir, "10.66.0.1", 8080, runner)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.AutoConfigure(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	view := manager.View()
	if !view.Active || !view.Status.Healthy || view.AdapterName != "以太网 2" {
		t.Fatalf("unexpected configured view: %#v", view)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "network-session.json")); err != nil {
		t.Fatalf("recovery point missing: %v", err)
	}

	if err := manager.Repair(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetAutoRepair(false); err != nil {
		t.Fatal(err)
	}
	if err := manager.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if manager.View().Active {
		t.Fatal("manager remained active after restore")
	}
	if _, err := os.Stat(filepath.Join(dataDir, "network-session.json")); !os.IsNotExist(err) {
		t.Fatalf("recovery point was not removed: %v", err)
	}

	callsMu.Lock()
	gotCalls := append([]string(nil), calls...)
	callsMu.Unlock()
	wantCalls := []string{
		"Detect-Network.ps1", "Configure-Network.ps1", "Get-NetworkStatus.ps1",
		"Repair-Network.ps1", "Get-NetworkStatus.ps1", "Restore-Network.ps1",
	}
	if !reflect.DeepEqual(gotCalls, wantCalls) {
		t.Fatalf("unexpected lifecycle calls:\n got %v\nwant %v", gotCalls, wantCalls)
	}
}

func TestDecodePowerShellJSONWithBOM(t *testing.T) {
	var result map[string]bool
	if err := decodePowerShellJSON([]byte("\ufeff  {\"ok\":true}\r\n"), &result); err != nil {
		t.Fatal(err)
	}
	if !result["ok"] {
		t.Fatal("JSON result was not decoded")
	}
}

func TestConfigureRollsBackWhenSelfCheckFails(t *testing.T) {
	dataDir := t.TempDir()
	scriptsDir := t.TempDir()
	for _, name := range []string{"Configure-Network.ps1", "Get-NetworkStatus.ps1", "Restore-Network.ps1"} {
		if err := os.WriteFile(filepath.Join(scriptsDir, name), []byte("# test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var callsMu sync.Mutex
	var calls []string
	runner := func(_ context.Context, script string, _ ...string) ([]byte, error) {
		name := filepath.Base(script)
		callsMu.Lock()
		calls = append(calls, name)
		callsMu.Unlock()
		switch name {
		case "Configure-Network.ps1":
			return []byte(`{"Adapter":"以太网 2","Address":"10.66.0.1","BackupPath":"C:\\MiniChat\\backup.json"}`), nil
		case "Get-NetworkStatus.ps1":
			return nil, errors.New("diagnostic failed")
		case "Restore-Network.ps1":
			return []byte(`{"Restored":true}`), nil
		default:
			return nil, errors.New("unexpected script")
		}
	}
	manager, err := newNetworkManager(dataDir, scriptsDir, "10.66.0.1", 8080, runner)
	if err != nil {
		t.Fatal(err)
	}
	if err := manager.Configure(context.Background(), "以太网 2"); err == nil {
		t.Fatal("configuration unexpectedly succeeded after failed self-check")
	}
	if manager.View().Active {
		t.Fatal("network remained active after failed self-check")
	}
	callsMu.Lock()
	gotCalls := append([]string(nil), calls...)
	callsMu.Unlock()
	wantCalls := []string{"Configure-Network.ps1", "Get-NetworkStatus.ps1", "Restore-Network.ps1"}
	if !reflect.DeepEqual(gotCalls, wantCalls) {
		t.Fatalf("unexpected rollback calls: got %v want %v", gotCalls, wantCalls)
	}
}
