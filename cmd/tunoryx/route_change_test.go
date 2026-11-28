package main

import (
	"context"
	"testing"
)

func TestRouteChangeCancelsOnlySessionsUsingPreviousRoute(t *testing.T) {
	manager, err := newClientManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const owner = "primary/user/alice"
	start := func(ip, key string) *clientSession {
		t.Helper()
		session, err := manager.begin(context.Background(), ip)
		if err != nil {
			t.Fatal(err)
		}
		session.routeKey = key
		t.Cleanup(session.finish)
		return session
	}
	first := start("192.168.0.1", owner)
	second := start("192.168.0.2", owner)
	otherUser := start("192.168.0.1", "primary/user/bob")
	otherListener := start("192.168.0.1", "office/user/alice")
	if err := manager.saveRoute(owner, "region:DE"); err != nil {
		t.Fatal(err)
	}
	if first.ctx.Err() == nil || second.ctx.Err() == nil || otherUser.ctx.Err() != nil || otherListener.ctx.Err() != nil {
		t.Fatal("route change canceled the wrong sessions")
	}
	newSession := start("192.168.0.3", owner)
	if err := manager.saveRoute(owner, "region:DE"); err != nil || newSession.ctx.Err() != nil {
		t.Fatal("unchanged route interrupted a connection", err)
	}
	if err := manager.saveRoute(owner, ""); err != nil || newSession.ctx.Err() == nil {
		t.Fatal("switching to automatic did not retire the previous connection", err)
	}
}
