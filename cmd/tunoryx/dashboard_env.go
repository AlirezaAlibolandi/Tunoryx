package main

import (
	"errors"
	"fmt"
	"strconv"
)

func dashboardPortFromEnv(fallback int, value string) (int, error) {
	if value == "" {
		return fallback, nil
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, errors.New("DASHBOARD_PORT must be an integer between 1 and 65535")
		}
	}
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return 0, errors.New("DASHBOARD_PORT must be an integer between 1 and 65535")
	}
	return port, nil
}

func dashboardHostFromEnv(fallback, value string) (string, error) {
	if value == "" {
		return bindIP(fallback)
	}
	host, err := bindIP(value)
	if err != nil {
		return "", fmt.Errorf("DASHBOARD_HOST: %w", err)
	}
	return host, nil
}
