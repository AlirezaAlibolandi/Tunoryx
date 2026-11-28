package main

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
)

func bindIP(value string) (string, error) {
	if value == "" || strings.EqualFold(value, "localhost") {
		return "127.0.0.1", nil
	}
	ip, err := netip.ParseAddr(value)
	if err != nil || ip.Zone() != "" || ip.IsMulticast() || ip.String() == "255.255.255.255" {
		return "", fmt.Errorf("invalid bind address %q: use a local IP address", value)
	}
	return ip.Unmap().String(), nil
}

func bindEndpoint(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }

func clientEndpoint(addr string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return addr
	}
	if host == "0.0.0.0" {
		host = "127.0.0.1"
	}
	if host == "::" {
		host = "::1"
	}
	return net.JoinHostPort(host, port)
}

func dashboardHostAllowed(r *http.Request, addr string) bool {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	requested, requestedPort, err := net.SplitHostPort(r.Host)
	if err != nil || requestedPort != port {
		return false
	}
	bind, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	bind = bind.Unmap()
	if bind.IsUnspecified() {
		local, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
		if !ok {
			return false
		}
		ip, ok := netip.AddrFromSlice(local.IP)
		if !ok {
			return false
		}
		bind = ip.Unmap()
	}
	if strings.EqualFold(requested, "localhost") {
		return bind.IsLoopback()
	}
	ip, err := netip.ParseAddr(requested)
	return err == nil && ip.Unmap() == bind
}

func bindNetwork(host string) string {
	if ip, err := netip.ParseAddr(host); err == nil && ip.Is6() {
		return "tcp6"
	}
	return "tcp4"
}
