package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type AdapterCandidate struct {
	Name                 string `json:"Name"`
	Description          string `json:"Description"`
	InterfaceGUID        string `json:"InterfaceGuid"`
	InterfaceIndex       int    `json:"InterfaceIndex"`
	Status               string `json:"Status"`
	LinkSpeed            string `json:"LinkSpeed"`
	IsUSB                bool   `json:"IsUsb"`
	HasDefaultGateway    bool   `json:"HasDefaultGateway"`
	HasConfiguredAddress bool   `json:"HasConfiguredAddress"`
	Safe                 bool   `json:"Safe"`
	Score                int    `json:"Score"`
}

type NetworkStatus struct {
	CheckedAt                   string `json:"CheckedAt"`
	AdapterName                 string `json:"AdapterName"`
	AdapterFound                bool   `json:"AdapterFound"`
	AdapterUp                   bool   `json:"AdapterUp"`
	AddressConfigured           bool   `json:"AddressConfigured"`
	DirectRouteConfigured       bool   `json:"DirectRouteConfigured"`
	TeamDefaultGatewayEmpty     bool   `json:"TeamDefaultGatewayEmpty"`
	ExternalDefaultGatewayFound bool   `json:"ExternalDefaultGatewayFound"`
	FirewallReady               bool   `json:"FirewallReady"`
	ForwardingDisabled          bool   `json:"ForwardingDisabled"`
	BridgeDisabled              bool   `json:"BridgeDisabled"`
	ICSDisabled                 bool   `json:"IcsDisabled"`
	SubnetConflictFree          bool   `json:"SubnetConflictFree"`
	DNSEmpty                    bool   `json:"DnsEmpty"`
	Healthy                     bool   `json:"Healthy"`
	CanRepair                   bool   `json:"CanRepair"`
	Message                     string `json:"Message"`
}

type NetworkView struct {
	Supported       bool               `json:"supported"`
	Active          bool               `json:"active"`
	RecoveryPending bool               `json:"recoveryPending"`
	AutoRepair      bool               `json:"autoRepair"`
	AdapterName     string             `json:"adapterName"`
	LastError       string             `json:"lastError,omitempty"`
	Status          NetworkStatus      `json:"status"`
	Candidates      []AdapterCandidate `json:"candidates"`
}

type networkConfig struct {
	AdapterName string `json:"adapterName"`
	AutoRepair  bool   `json:"autoRepair"`
}

type networkSession struct {
	AdapterName string `json:"adapterName"`
	BackupPath  string `json:"backupPath"`
	Active      bool   `json:"active"`
}

type configureResult struct {
	Adapter    string `json:"Adapter"`
	Address    string `json:"Address"`
	BackupPath string `json:"BackupPath"`
}

type powerShellRunner func(context.Context, string, ...string) ([]byte, error)

type detectResult struct {
	Recommended string             `json:"Recommended"`
	Adapters    []AdapterCandidate `json:"Adapters"`
}

type NetworkManager struct {
	opMu sync.Mutex
	mu   sync.RWMutex

	scriptsDir  string
	dataDir     string
	address     string
	port        int
	configPath  string
	sessionPath string

	adapterName     string
	backupPath      string
	active          bool
	recoveryPending bool
	autoRepair      bool
	lastError       string
	status          NetworkStatus
	candidates      []AdapterCandidate
	runner          powerShellRunner
}

func NewNetworkManager(dataDir, scriptsDir, address string, port int) (*NetworkManager, error) {
	if !networkControlSupported() {
		return nil, errors.New("局域网网络控制仅支持 Windows")
	}
	return newNetworkManager(dataDir, scriptsDir, address, port, runPowerShell)
}

func newNetworkManager(dataDir, scriptsDir, address string, port int, runner powerShellRunner) (*NetworkManager, error) {
	manager := &NetworkManager{
		scriptsDir:  scriptsDir,
		dataDir:     dataDir,
		address:     address,
		port:        port,
		configPath:  filepath.Join(dataDir, "network-config.json"),
		sessionPath: filepath.Join(dataDir, "network-session.json"),
		autoRepair:  true,
		runner:      runner,
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		return nil, err
	}
	var config networkConfig
	if err := readJSONFile(manager.configPath, &config); err == nil {
		manager.adapterName = config.AdapterName
		manager.autoRepair = config.AutoRepair
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("读取网络配置：%w", err)
	}
	return manager, nil
}

func (m *NetworkManager) RecoverPreviousSession(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	_, err := m.recoverPreviousSessionLocked(ctx)
	return err
}

func (m *NetworkManager) recoverPreviousSessionLocked(ctx context.Context) (bool, error) {
	var session networkSession
	if err := readJSONFile(m.sessionPath, &session); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		message := fmt.Sprintf("读取上次会话失败：%v", err)
		m.setLastError(message)
		return true, errors.New(message)
	}
	if !session.Active || session.BackupPath == "" {
		_ = os.Remove(m.sessionPath)
		return false, nil
	}
	m.mu.Lock()
	m.adapterName = session.AdapterName
	m.backupPath = session.BackupPath
	m.active = true
	m.recoveryPending = true
	m.mu.Unlock()
	if _, err := m.run(ctx, "Restore-Network.ps1", "-BackupPath", session.BackupPath, "-Json"); err != nil {
		m.setLastError("上次程序异常退出，自动恢复失败：" + err.Error())
		return true, errors.New(m.View().LastError)
	}
	m.mu.Lock()
	m.active = false
	m.backupPath = ""
	m.recoveryPending = false
	m.lastError = ""
	m.status = NetworkStatus{AdapterName: session.AdapterName, Message: "检测到上次未正常退出，电脑网络已恢复。"}
	m.mu.Unlock()
	if err := os.Remove(m.sessionPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.mu.Lock()
		m.active = true
		m.recoveryPending = true
		m.backupPath = session.BackupPath
		m.mu.Unlock()
		message := "旧网卡设置已恢复，但无法删除会话恢复点：" + err.Error()
		m.setLastError(message)
		return true, errors.New(message)
	}
	return true, nil
}

func (m *NetworkManager) Detect(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.detectLocked(ctx)
}

func (m *NetworkManager) detectLocked(ctx context.Context) error {
	output, err := m.run(ctx, "Detect-Network.ps1")
	if err != nil {
		m.setLastError("检测有线网卡失败：" + err.Error())
		return errors.New(m.View().LastError)
	}
	var detected detectResult
	if err := decodePowerShellJSON(output, &detected); err != nil {
		m.setLastError("解析网卡检测结果失败：" + err.Error())
		return errors.New(m.View().LastError)
	}
	m.mu.Lock()
	m.candidates = detected.Adapters
	if m.adapterName == "" {
		m.adapterName = detected.Recommended
	}
	m.mu.Unlock()
	return nil
}

func (m *NetworkManager) Configure(ctx context.Context, adapter string) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	adapter = strings.TrimSpace(adapter)
	if adapter == "" {
		return errors.New("必须选择团队有线网卡")
	}

	m.mu.RLock()
	active := m.active
	currentAdapter := m.adapterName
	recoveryPending := m.recoveryPending
	m.mu.RUnlock()
	if recoveryPending {
		return errors.New("电脑网络仍在等待恢复，请先点击“恢复电脑网络”")
	}
	if active {
		if currentAdapter == adapter {
			return m.repairLocked(ctx)
		}
		if err := m.restoreLocked(ctx); err != nil {
			return err
		}
	}

	output, err := m.run(ctx, "Configure-Network.ps1", "-Role", "Host", "-AdapterName", adapter,
		"-Address", m.address, "-Port", strconv.Itoa(m.port), "-SessionPath", m.sessionPath, "-Json")
	if err != nil {
		rolledBack, rollbackErr := m.recoverPreviousSessionLocked(ctx)
		message := "配置团队网卡失败：" + err.Error()
		if rollbackErr != nil {
			message += "；自动恢复也失败：" + rollbackErr.Error()
		} else if rolledBack {
			message += "；电脑网络已恢复"
		}
		m.setLastError(message)
		return errors.New(m.View().LastError)
	}
	var result configureResult
	if err := decodePowerShellJSON(output, &result); err != nil || result.BackupPath == "" {
		if err == nil {
			err = errors.New("配置脚本没有返回备份路径")
		}
		rolledBack, rollbackErr := m.recoverPreviousSessionLocked(ctx)
		message := "解析配置结果失败：" + err.Error()
		if rollbackErr != nil {
			message += "；自动恢复也失败：" + rollbackErr.Error()
		} else if rolledBack {
			message += "；电脑网络已恢复"
		}
		m.setLastError(message)
		return errors.New(m.View().LastError)
	}

	m.mu.Lock()
	m.adapterName = result.Adapter
	m.backupPath = result.BackupPath
	m.active = true
	m.recoveryPending = false
	m.lastError = ""
	config := networkConfig{AdapterName: m.adapterName, AutoRepair: m.autoRepair}
	session := networkSession{AdapterName: m.adapterName, BackupPath: m.backupPath, Active: true}
	m.mu.Unlock()

	if err := writeJSONAtomic(m.configPath, config); err != nil {
		if restoreErr := m.restoreLocked(ctx); restoreErr != nil {
			return fmt.Errorf("保存网卡选择失败：%v；自动恢复也失败：%w", err, restoreErr)
		}
		return fmt.Errorf("保存网卡选择：%w", err)
	}
	if err := writeJSONAtomic(m.sessionPath, session); err != nil {
		if restoreErr := m.restoreLocked(ctx); restoreErr != nil {
			return fmt.Errorf("保存恢复点失败：%v；自动恢复也失败：%w", err, restoreErr)
		}
		return fmt.Errorf("保存恢复点：%w", err)
	}
	if err := m.refreshLocked(ctx); err != nil {
		refreshError := err
		if restoreErr := m.restoreLocked(ctx); restoreErr != nil {
			return fmt.Errorf("配置后的网络自检失败：%v；自动回滚也失败：%w", refreshError, restoreErr)
		}
		return fmt.Errorf("配置后的网络自检失败，网卡已自动回滚：%w", refreshError)
	}
	return nil
}

func (m *NetworkManager) Repair(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.repairLocked(ctx)
}

func (m *NetworkManager) repairLocked(ctx context.Context) error {
	m.mu.RLock()
	active := m.active
	adapter := m.adapterName
	recoveryPending := m.recoveryPending
	m.mu.RUnlock()
	if recoveryPending {
		return errors.New("电脑网络仍在等待恢复，请先点击“恢复电脑网络”")
	}
	if !active {
		return errors.New("团队网络尚未启用")
	}
	if _, err := m.run(ctx, "Repair-Network.ps1", "-AdapterName", adapter,
		"-Address", m.address, "-Port", strconv.Itoa(m.port)); err != nil {
		m.setLastError("修复失败：" + err.Error())
		return errors.New(m.View().LastError)
	}
	m.setLastError("")
	return m.refreshLocked(ctx)
}

func (m *NetworkManager) Restore(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.restoreLocked(ctx)
}

func (m *NetworkManager) restoreLocked(ctx context.Context) error {
	m.mu.RLock()
	active := m.active
	backupPath := m.backupPath
	m.mu.RUnlock()
	if !active {
		_, err := m.recoverPreviousSessionLocked(ctx)
		if err != nil {
			return err
		}
		return nil
	}
	if _, err := m.run(ctx, "Restore-Network.ps1", "-BackupPath", backupPath, "-Json"); err != nil {
		m.mu.Lock()
		m.recoveryPending = true
		m.mu.Unlock()
		m.setLastError("恢复原网卡设置失败：" + err.Error())
		return errors.New(m.View().LastError)
	}
	m.mu.Lock()
	m.active = false
	m.backupPath = ""
	m.recoveryPending = false
	m.lastError = ""
	m.status = NetworkStatus{AdapterName: m.adapterName, Message: "已恢复该网卡启动前的设置。"}
	m.mu.Unlock()
	if err := os.Remove(m.sessionPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		m.mu.Lock()
		m.active = true
		m.recoveryPending = true
		m.backupPath = backupPath
		m.mu.Unlock()
		message := "网卡已恢复，但无法删除会话恢复点：" + err.Error()
		m.setLastError(message)
		return errors.New(message)
	}
	return nil
}

func (m *NetworkManager) Refresh(ctx context.Context) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.refreshLocked(ctx)
}

func (m *NetworkManager) refreshLocked(ctx context.Context) error {
	m.mu.RLock()
	adapter := m.adapterName
	m.mu.RUnlock()
	if adapter == "" {
		return nil
	}
	output, err := m.run(ctx, "Get-NetworkStatus.ps1", "-AdapterName", adapter,
		"-Address", m.address, "-Port", strconv.Itoa(m.port))
	if err != nil {
		m.setLastError("网络诊断失败：" + err.Error())
		return errors.New(m.View().LastError)
	}
	var status NetworkStatus
	if err := decodePowerShellJSON(output, &status); err != nil {
		m.setLastError("解析诊断结果失败：" + err.Error())
		return errors.New(m.View().LastError)
	}
	m.mu.Lock()
	m.status = status
	m.lastError = ""
	m.mu.Unlock()
	return nil
}

func (m *NetworkManager) SetAutoRepair(enabled bool) error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	m.mu.Lock()
	m.autoRepair = enabled
	config := networkConfig{AdapterName: m.adapterName, AutoRepair: enabled}
	m.mu.Unlock()
	return writeJSONAtomic(m.configPath, config)
}

func (m *NetworkManager) StartMonitor(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				view := m.View()
				if !view.Active || view.RecoveryPending {
					continue
				}
				_ = m.Refresh(ctx)
				view = m.View()
				if view.Active && view.AutoRepair && !view.Status.Healthy && view.Status.CanRepair &&
					view.Status.AdapterUp && view.Status.ExternalDefaultGatewayFound {
					_ = m.Repair(ctx)
				}
			}
		}
	}()
}

func (m *NetworkManager) View() NetworkView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return NetworkView{
		Supported:       true,
		Active:          m.active,
		RecoveryPending: m.recoveryPending,
		AutoRepair:      m.autoRepair,
		AdapterName:     m.adapterName,
		LastError:       m.lastError,
		Status:          m.status,
		Candidates:      append([]AdapterCandidate(nil), m.candidates...),
	}
}

func (m *NetworkManager) setLastError(message string) {
	m.mu.Lock()
	m.lastError = message
	m.mu.Unlock()
}

func (m *NetworkManager) run(ctx context.Context, script string, args ...string) ([]byte, error) {
	path := filepath.Join(m.scriptsDir, script)
	if _, err := os.Stat(path); err != nil {
		return nil, fmt.Errorf("找不到网络脚本 %s", path)
	}
	return m.runner(ctx, path, args...)
}

func decodePowerShellJSON(output []byte, target any) error {
	output = []byte(strings.TrimSpace(strings.TrimPrefix(string(output), "\ufeff")))
	if len(output) == 0 {
		return errors.New("PowerShell 没有返回结果")
	}
	if err := json.Unmarshal(output, target); err != nil {
		return fmt.Errorf("%w（输出：%s）", err, truncate(string(output), 300))
	}
	return nil
}

func truncate(value string, maximum int) string {
	if len(value) <= maximum {
		return value
	}
	return value[:maximum] + "…"
}

func readJSONFile(path string, target any) error {
	content, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(content, target)
}

func writeJSONAtomic(path string, value any) error {
	content, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	temporary, err := os.CreateTemp(filepath.Dir(path), ".network-*.tmp")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0600); err != nil {
		_ = temporary.Close()
		return err
	}
	if _, err := temporary.Write(content); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		_ = temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return replaceFile(temporaryPath, path)
}
