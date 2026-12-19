package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"gopkg.in/yaml.v3"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"tunoryx/internal/gateway"
	"tunoryx/internal/storage"
)

type config struct {
	Speed     string `yaml:"speed_probe"`
	MixedHost string `yaml:"mixed_host"`
	AdminHost string `yaml:"dashboard_host"`
	Mixed     int    `yaml:"mixed_port"`
	Admin     int    `yaml:"dashboard_port"`
	Workers   int    `yaml:"max_checkers"`
	Probe     string `yaml:"exit_probe"`
	Data      string `yaml:"data_dir"`
}

func load(path string, d any) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	return dec.Decode(d)
}
func bounded(r io.Reader) (string, error) {
	const limit = 16 << 20
	b, e := io.ReadAll(io.LimitReader(r, limit+1))
	if len(b) > limit {
		return "", errors.New("input exceeds 16 MiB")
	}
	return string(b), e
}
func main() {
	if e := run(); e != nil {
		log.Fatal(e)
	}
}
func run() error {
	cfg := flag.String("config", "configs/default.yaml", "configuration")
	sources := flag.String("sources", "configs/sources.yaml", "sources")
	ignoreNetwork := flag.Bool("ignore-network-settings", false, "ignore dashboard-saved network settings for recovery")
	bind := flag.String("bind", "", "override proxy and dashboard bind IPs")
	proxyBind := flag.String("proxy-bind", "", "override primary proxy bind IP")
	dashboardBind := flag.String("dashboard-bind", "", "override dashboard bind IP")
	argv := os.Args[1:]
	if len(argv) > 0 && argv[0] == "serve" {
		argv = argv[1:]
	}
	if e := flag.CommandLine.Parse(argv); e != nil {
		return e
	}
	c := config{AdminHost: "127.0.0.1", Admin: 9090}
	if e := load(*cfg, &c); e != nil {
		return e
	}
	var savedNetwork *networkSettings
	if !*ignoreNetwork {
		var err error
		savedNetwork, err = readNetwork(c.Data)
		if err != nil {
			return err
		}
		if savedNetwork != nil {
			savedNetwork.apply(&c)
		}
	}
	dashboardPortValue := os.Getenv("DASHBOARD_PORT")
	dashboardPort, err := dashboardPortFromEnv(c.Admin, dashboardPortValue)
	if err != nil {
		return err
	}
	dashboardPortManaged := dashboardPortValue != ""
	c.Admin = dashboardPort
	if dashboardPortManaged && c.Admin == c.Mixed {
		return errors.New("DASHBOARD_PORT conflicts with the primary proxy port")
	}
	if savedNetwork != nil && dashboardPortManaged {
		savedNetwork.DashboardPort = dashboardPort
	}
	if *bind != "" {
		c.MixedHost, c.AdminHost = *bind, *bind
	}
	if *proxyBind != "" {
		c.MixedHost = *proxyBind
	}
	if *dashboardBind != "" {
		c.AdminHost = *dashboardBind
	}
	var e error
	if c.MixedHost, e = bindIP(c.MixedHost); e != nil {
		return e
	}
	dashboardHostValue := os.Getenv("DASHBOARD_HOST")
	dashboardHostManaged := dashboardHostValue != ""
	if c.AdminHost, e = dashboardHostFromEnv(c.AdminHost, dashboardHostValue); e != nil {
		return e
	}
	if savedNetwork != nil && dashboardHostManaged {
		savedNetwork.DashboardHost = c.AdminHost
	}
	u, e := url.Parse(c.Probe)
	if e != nil || u.Scheme != "https" || u.Host == "" || c.Mixed < 1 || c.Admin < 1 || c.Mixed > 65535 || c.Admin > 65535 || c.Mixed == c.Admin || c.Workers < 1 || c.Workers > 128 || c.Speed != "" && !gateway.ValidSpeedURL(c.Speed) || c.Data == "" {
		return errors.New("invalid configuration")
	}
	if e = os.MkdirAll(c.Data, 0700); e != nil {
		return e
	}
	t, e := cliSecret(c.Data)
	if e != nil {
		return e
	}
	addr := bindEndpoint(c.AdminHost, c.Admin)
	proxyAddr := bindEndpoint(c.MixedHost, c.Mixed)
	args := flag.Args()
	if len(args) > 0 && args[0] != "serve" {
		method, path := "GET", "/api/status"
		var body io.Reader
		switch args[0] {
		case "status":
		case "reset-admin":
			if len(args) != 1 {
				return errors.New("usage: tunoryx reset-admin")
			}
			method, path = "POST", "/api/admin/reset"
		case "import":
			if len(args) != 2 {
				return errors.New("usage: tunoryx import FILE")
			}
			f, e := os.Open(args[1])
			if e != nil {
				return e
			}
			defer f.Close()
			method, path, body = "POST", "/api/import", f
		default:
			return errors.New("commands: serve, status, import FILE, reset-admin")
		}
		req, _ := http.NewRequest(method, "http://"+clientEndpoint(addr)+path, body)
		req.Header.Set("Authorization", "Bearer "+t)
		cl := http.Client{Timeout: 2 * time.Minute, Transport: &http.Transport{}}
		resp, e := cl.Do(req)
		if e != nil {
			return e
		}
		defer resp.Body.Close()
		io.Copy(os.Stdout, resp.Body)
		if resp.StatusCode == 204 && args[0] == "reset-admin" {
			fmt.Printf("Administrator reset. Read %s and complete setup in the dashboard.\n", filepath.Join(c.Data, "setup-code"))
			return nil
		}
		if resp.StatusCode != 200 {
			return errors.New(resp.Status)
		}
		return nil
	}
	var feeds struct {
		Sources []string `yaml:"sources"`
	}
	if e = load(*sources, &feeds); e != nil {
		return e
	}
	for _, s := range feeds.Sources {
		u, e := url.Parse(s)
		if e != nil || u.Scheme != "https" || u.Host == "" {
			return errors.New("invalid HTTPS source")
		}
	}
	db, e := storage.Open(filepath.Join(c.Data, "tunoryx.db"))
	if e != nil {
		return e
	}
	defer db.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	p, e := gateway.New(ctx, db, c.Probe, c.Workers)
	if e != nil {
		return e
	}
	ledger, e := gateway.OpenTrafficLedger(filepath.Join(c.Data, "traffic-ledger.json"))
	if e != nil {
		return e
	}
	p.SetTrafficLedger(ledger)
	defer func() {
		if e := ledger.Flush(); e != nil {
			log.Print("traffic ledger save failed: ", e)
		}
	}()
	proxyPassword, e := initialProxyPassword(c.Data)
	if e != nil {
		return e
	}
	proxyAuth, e := newProxySettings(c.Data, proxyPassword)
	if e != nil {
		return e
	}
	if proxyPassword != "" {
		if e = proxyAuth.save(proxyAuth.snapshot()); e != nil {
			return e
		}
	}
	mux := http.NewServeMux()
	proxyAuth.routes(mux, c.MixedHost, c.Mixed, addr)
	routing, e := newRoutingSettings(c.Data, p)
	if e != nil {
		return e
	}
	routing.routes(mux)
	mux.HandleFunc("GET /api/traffic", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		period := q.Get("period")
		if period == "" {
			period = "today"
		}
		v, e := p.TrafficReport(period, q.Get("from"), q.Get("to"))
		if e != nil {
			http.Error(w, "invalid traffic report request", 400)
			return
		}
		respond(w, v)
	})
	subscriptions, e := newSources(c.Data, feeds.Sources, p)
	if e != nil {
		return e
	}
	subscriptions.routes(mux)
	servicePools, e := newServicePoolController(c.Data, p)
	if e != nil {
		return e
	}
	servicePools.routes(mux)
	healthyShare, e := newHealthyShare(c.Data, p.HealthyShareNodes)
	if e != nil {
		return e
	}
	healthyShare.routes(mux)
	custom, e := newCustomization(ctx, c.Data, p, subscriptions, proxyAuth, c.MixedHost, c.Mixed, c.Admin, c.Workers)
	if e != nil {
		return e
	}
	ledger.SetLocation(custom.timezone.location)
	monitoring(mux, p, custom.timezone)
	defer custom.close()
	if err := p.RestoreHealth(filepath.Join(c.Data, "proxy-health.json")); err != nil {
		log.Printf("health restore: %v; checking configurations normally", err)
	}
	subscriptions.policy = custom.sourcePolicy
	for _, i := range subscriptions.items {
		if !i.LastRefresh.IsZero() && !i.Disabled {
			policy := subscriptions.policyFor(i.ID)
			i.Updated = i.LastRefresh
			if !policy.AutoRefresh || time.Since(i.LastRefresh) < time.Duration(policy.IntervalMinutes)*time.Minute {
				i.queued = false
				i.State = "ready"
			}
		}
	}
	custom.pendingNetwork = savedNetwork
	custom.routes(mux)
	custom.networkRoutes(mux, c.Data, networkFromConfig(c), *ignoreNetwork || *bind != "" || *proxyBind != "" || *dashboardBind != "", dashboardPortManaged, dashboardHostManaged)
	for _, pattern := range []string{"POST /api/leases", "GET /api/leases", "PATCH /api/leases/{id}", "DELETE /api/leases/{id}"} {
		mux.HandleFunc(pattern, p.LeaseAPI)
	}
	dashboardRoutes(mux)
	mux.HandleFunc("GET /{$}", custom.usageHome)
	mux.HandleFunc("POST /{$}", custom.usageHome)
	telemetryRoutes(mux, p, c.Speed)
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(statusWithTimezone(p, custom.timezone))
	})
	mux.HandleFunc("POST /api/import", func(w http.ResponseWriter, r *http.Request) {
		s, e := bounded(r.Body)
		if e != nil {
			http.Error(w, "input too large", 413)
			return
		}
		report, e := subscriptions.importManual(s)
		if e != nil {
			http.Error(w, "import failed", 500)
			return
		}
		respond(w, report)
	})
	al, e := net.Listen(bindNetwork(c.AdminHost), addr)
	if e != nil {
		return e
	}
	defer al.Close()
	l, e := net.Listen(bindNetwork(c.MixedHost), proxyAddr)
	if e != nil {
		return e
	}
	defer l.Close()
	dashboardAuth, e := newDashboardAuth(c.Data, t)
	if e != nil {
		return e
	}
	admin := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second, Handler: dashboardAuth.wrap(mux, addr)}
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	wg.Go(func() { p.Run(ctx) })
	wg.Go(func() { ledger.Run(ctx) })
	wg.Go(func() { errs <- admin.Serve(al) })
	wg.Go(func() { errs <- custom.primaryServer().Serve(ctx, l) })
	if c.Speed != "" {
		wg.Go(func() { p.Calibrate(ctx, c.Speed) })
		wg.Go(func() { p.SampleSpeeds(ctx, c.Speed) })
	}
	wg.Go(func() { subscriptions.run(ctx) })
	if !dashboardAuth.configured() {
		log.Printf("first-run setup required; read %s on the server", filepath.Join(c.Data, "setup-code"))
	}
	log.Printf("dashboard bind=%s | proxy bind=%s", addr, l.Addr())
	ips := interfaceIPs()
	for _, endpoint := range advertisedEndpoints(addr, ips, netip.Addr{}) {
		log.Printf("dashboard http://%s", endpoint)
	}
	for _, endpoint := range advertisedEndpoints(proxyAddr, ips, netip.Addr{}) {
		log.Printf("proxy endpoint %s", endpoint)
	}
	if c.AdminHost != "127.0.0.1" && c.AdminHost != "::1" {
		log.Print("dashboard HTTP is not encrypted; restrict access to trusted networks")
	}
	select {
	case <-ctx.Done():
	case e = <-errs:
	}
	cancel()
	end, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	admin.Shutdown(end)
	wg.Wait()
	return e
}
