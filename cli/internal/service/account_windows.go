package service

import "errors"

// Runner runs as SYSTEM on Windows for now: no service account there yet.
func RunnerAccount() string { return "" }

func prepareRunnerAccount() error {
	return errors.New("Runner has no account of its own on Windows yet")
}

func releaseRunnerHome() {}

func TunnelAccount() string { return "" }

func RemoveAccount(string) error { return nil }
