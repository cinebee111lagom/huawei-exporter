package main

import (
	"context"
	"flag"
	"fmt"
	s "github.com/gosnmp/gosnmp"
	p "github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"gopkg.in/yaml.v3"
	"log"
	"net/http"
	"net/netip"
	"os"
	"regexp"
	"strings"
	"time"
)

type Device struct {
	IP           string
	Port         uint16
	CommunityEnv string `yaml:"community_env"`
	Scalars      map[string]string
	secret       string
}

func config(path string) (map[string]Device, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	var ds map[string]Device
	if e = dec.Decode(&ds); e != nil {
		return nil, e
	}
	if len(ds) == 0 {
		return nil, fmt.Errorf("empty device list")
	}
	name := regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")
	oid := regexp.MustCompile("^[.]1[.]3[.]6[.]1([.][0-9]+)+$")
	for id, d := range ds {
		if _, e := netip.ParseAddr(d.IP); e != nil || !regexp.MustCompile("^[a-zA-Z0-9_-]+$").MatchString(id) {
			return nil, fmt.Errorf("invalid device %q or IP", id)
		}
		if d.Port == 0 {
			d.Port = 161
		}
		d.secret = os.Getenv(d.CommunityEnv)
		if d.secret == "" {
			return nil, fmt.Errorf("%s: missing community environment variable %q", id, d.CommunityEnv)
		}
		for k, v := range d.Scalars {
			if !name.MatchString(k) || !oid.MatchString(v) {
				return nil, fmt.Errorf("%s: invalid scalar %q", id, k)
			}
		}
		ds[id] = d
	}
	return ds, nil
}
func readNumber(c *s.GoSNMP, oid string) (float64, error) {
	pkt, e := c.Get([]string{oid})
	if e != nil {
		return 0, e
	}
	if pkt.Error != s.NoError || len(pkt.Variables) != 1 || pkt.Variables[0].Name != oid {
		return 0, fmt.Errorf("invalid response for %s", oid)
	}
	v := pkt.Variables[0]
	switch v.Type {
	case s.Integer, s.Gauge32, s.TimeTicks, s.Counter32, s.Counter64:
		return numeric(v), nil
	}
	return 0, fmt.Errorf("missing or nonnumeric OID %s", oid)
}
func numeric(v s.SnmpPDU) float64 { x, _ := s.ToBigInt(v.Value).Float64(); return x }
func collect(ctx context.Context, id string, d Device, r *p.Registry) error {
	c := &s.GoSNMP{Target: d.IP, Port: d.Port, Community: d.secret, Version: s.Version2c, Timeout: 2 * time.Second, Retries: 1, Context: ctx, MaxRepetitions: 20}
	if e := c.Connect(); e != nil {
		return e
	}
	defer c.Conn.Close()
	gauge := func(name, help string, x float64) {
		g := p.NewGauge(p.GaugeOpts{Name: "huawei_" + name, Help: help})
		g.Set(x)
		r.MustRegister(g)
	}
	u, e := readNumber(c, ".1.3.6.1.2.1.1.3.0")
	if e != nil {
		return e
	}
	gauge("uptime_seconds", "Seconds since SNMP management initialization.", u/100)
	for k, oid := range d.Scalars {
		x, e := readNumber(c, oid)
		if e != nil {
			return e
		}
		gauge("custom_"+k, "SNMP value at "+oid, x)
	}
	for _, col := range []struct {
		oid, name string
		counter   bool
	}{
		{".1.3.6.1.2.1.2.2.1.8", "oper_status", false},
		{".1.3.6.1.2.1.31.1.1.1.6", "receive_bytes_total", true},
		{".1.3.6.1.2.1.31.1.1.1.10", "transmit_bytes_total", true},
	} {
		name := "huawei_interface_" + col.name
		labels := []string{"if_index"}
		g := p.NewGaugeVec(p.GaugeOpts{Name: name, Help: "IF-MIB operational status (1 up, 2 down)."}, labels)
		b := p.NewCounterVec(p.CounterOpts{Name: name, Help: "IF-MIB high capacity octet counter."}, labels)
		if col.counter {
			r.MustRegister(b)
		} else {
			r.MustRegister(g)
		}
		count := 0
		e := c.BulkWalk(col.oid, func(v s.SnmpPDU) error {
			idx := strings.TrimPrefix(v.Name, col.oid+".")
			if col.counter && v.Type == s.Counter64 {
				b.WithLabelValues(idx).Add(float64(s.ToBigInt(v.Value).Uint64()))
			} else if !col.counter && v.Type == s.Integer {
				g.WithLabelValues(idx).Set(float64(s.ToBigInt(v.Value).Int64()))
			} else {
				return fmt.Errorf("unexpected type for %s", v.Name)
			}
			count++
			return nil
		})
		if e != nil {
			return e
		}
		if count == 0 {
			return fmt.Errorf("empty column %s", col.oid)
		}
	}
	optional(c, r)
	return nil
}

type poll func(context.Context, string, Device, *p.Registry) error

func handler(ds map[string]Device, fn poll) http.Handler {
	mux := http.NewServeMux()
	netmap := topology(mux, ds)
	mux.Handle("GET /metrics", promhttp.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintln(w, "ok") })
	slots := make(chan struct{}, 16)
	mux.HandleFunc("GET /probe", func(w http.ResponseWriter, q *http.Request) {
		id := q.URL.Query().Get("target")
		d, ok := ds[id]
		if !ok {
			http.Error(w, "unknown target", 404)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 503)
			return
		}
		start := time.Now()
		ctx, cancel := context.WithTimeout(q.Context(), 10*time.Second)
		defer cancel()
		r := p.NewRegistry()
		up := p.NewGauge(p.GaugeOpts{Name: "huawei_up", Help: "Whether all required SNMP queries succeeded."})
		reachable := p.NewGauge(p.GaugeOpts{Name: "huawei_snmp_reachable", Help: "Whether sysUpTime was readable."})
		e := fn(ctx, id, d, r)
		netmap.record(id, r, e == nil)
		if e != nil {
			fs, _ := r.Gather()
			for _, f := range fs {
				if f.GetName() == "huawei_uptime_seconds" {
					reachable.Set(1)
				}
			}
			log.Printf("target=%s: %v", id, e)
			r = p.NewRegistry()
		} else {
			up.Set(1)
			reachable.Set(1)
		}
		duration := p.NewGauge(p.GaugeOpts{Name: "huawei_scrape_duration_seconds", Help: "SNMP collection time."})
		duration.Set(time.Since(start).Seconds())
		r.MustRegister(up, duration, reachable)
		promhttp.HandlerFor(r, promhttp.HandlerOpts{}).ServeHTTP(w, q)
	})
	return mux
}
func main() {
	file := flag.String("config", "devices.yml", "device configuration")
	addr := flag.String("listen", ":9116", "HTTP address")
	flag.Parse()
	ds, e := config(*file)
	if e != nil {
		log.Fatal(e)
	}
	srv := http.Server{Addr: *addr, Handler: handler(ds, collect), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
