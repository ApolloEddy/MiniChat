//go:build windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var consoleControlCallback uintptr

func networkControlSupported() bool {
	return true
}

func runPowerShell(ctx context.Context, scriptPath string, args ...string) ([]byte, error) {
	commandArgs := []string{"-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", scriptPath}
	commandArgs = append(commandArgs, args...)
	command := exec.CommandContext(ctx, "powershell.exe", commandArgs...)
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := command.Output()
	if err == nil {
		return output, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		message := strings.TrimSpace(string(exitError.Stderr))
		if message != "" {
			return nil, errors.New(message)
		}
	}
	return nil, err
}

func processIsElevated() (bool, error) {
	command := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-Command",
		"$p=[Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent(); $p.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	output, err := command.Output()
	if err != nil {
		return false, err
	}
	return strings.EqualFold(strings.TrimSpace(string(output)), "true"), nil
}

func relaunchElevated() error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	absoluteExecutable, err := filepath.Abs(executable)
	if err != nil {
		return err
	}
	arguments := make([]string, 0, len(os.Args)-1)
	for _, argument := range os.Args[1:] {
		arguments = append(arguments, syscall.EscapeArg(argument))
	}
	command := exec.Command("powershell.exe", "-NoLogo", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command",
		"Start-Process -FilePath $env:MINICHAT_EXE -ArgumentList $env:MINICHAT_ARGS -WorkingDirectory $env:MINICHAT_DIR -Verb RunAs")
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	command.Env = append(os.Environ(),
		"MINICHAT_EXE="+absoluteExecutable,
		"MINICHAT_ARGS="+strings.Join(arguments, " "),
		"MINICHAT_DIR="+filepath.Dir(absoluteExecutable),
	)
	return command.Run()
}

func installCloseHandler(requestStop func(), shutdownComplete <-chan struct{}) func() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	setConsoleCtrlHandler := kernel32.NewProc("SetConsoleCtrlHandler")
	consoleControlCallback = syscall.NewCallback(func(controlType uint) uintptr {
		// CTRL_CLOSE_EVENT, CTRL_LOGOFF_EVENT and CTRL_SHUTDOWN_EVENT are not
		// delivered through os/signal. Hold the console open while restoration runs.
		if controlType != 2 && controlType != 5 && controlType != 6 {
			return 0
		}
		requestStop()
		select {
		case <-shutdownComplete:
		case <-time.After(12 * time.Second):
		}
		return 1
	})
	result, _, _ := setConsoleCtrlHandler.Call(consoleControlCallback, 1)
	if result == 0 {
		return func() {}
	}
	return func() {
		_, _, _ = setConsoleCtrlHandler.Call(consoleControlCallback, 0)
	}
}

func replaceFile(source, destination string) error {
	sourcePointer, err := syscall.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	destinationPointer, err := syscall.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	moveFileEx := kernel32.NewProc("MoveFileExW")
	// MOVEFILE_REPLACE_EXISTING | MOVEFILE_WRITE_THROUGH
	result, _, callErr := moveFileEx.Call(
		uintptr(unsafe.Pointer(sourcePointer)),
		uintptr(unsafe.Pointer(destinationPointer)),
		uintptr(0x1|0x8),
	)
	if result == 0 {
		if callErr != nil && callErr != syscall.Errno(0) {
			return callErr
		}
		return errors.New("MoveFileExW 失败")
	}
	return nil
}
