//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
)

func networkControlSupported() bool {
	return false
}

func runPowerShell(_ context.Context, _ string, _ ...string) ([]byte, error) {
	return nil, errors.New("PowerShell 网络控制仅支持 Windows")
}

func processIsElevated() (bool, error) {
	return true, nil
}

func relaunchElevated() error {
	return nil
}

func installCloseHandler(_ func(), _ <-chan struct{}) func() {
	return func() {}
}

func replaceFile(source, destination string) error {
	return os.Rename(source, destination)
}
