package main

import (
	_ "embed"
	"encoding/json"
	s "github.com/gosnmp/gosnmp"
	p "github.com/prometheus/client_golang/prometheus"
	"net/http"
	"strings"
	"sync"
	"time"
)

const entity = ".1.3.6.1.4.1.2011.5.25.31.1.1.1.1."
const neighbor = ".1.0.8802.1.1.2.1.4.1.1.9"

type walker interface {
	BulkWalk(string, s.WalkFunc) error
}

func optional(c walker, r *p.Registry) {
	for _, col := range []struct{ oid, key string }{{entity + "5", "cpu"}, {entity + "7", "memory"}} {
		g := p.NewGaugeVec(p.GaugeOpts{Name: "huawei_" + col.key + "_percent", Help: "Huawei entity utilization in percent."}, []string{"entity_index"})
		err := c.BulkWalk(col.oid, func(v s.SnmpPDU) error {
			if v.Type == s.Integer || v.Type == s.Gauge32 {
				if n := numeric(v); n >= 0 && n <= 100 {
					g.WithLabelValues(strings.TrimPrefix(v.Name, col.oid+".")).Set(n)
				}
			}
			return nil
		})
		if err == nil {
			r.MustRegister(g)
		}
	}
	links := p.NewGaugeVec(p.GaugeOpts{Name: "huawei_lldp_neighbor", Help: "Advertised remote system by local LLDP port."}, []string{"local_port", "remote"})
	err := c.BulkWalk(neighbor, func(v s.SnmpPDU) error {
		a := strings.Split(strings.TrimPrefix(v.Name, neighbor+"."), ".")
		b, ok := v.Value.([]byte)
		if ok && len(a) == 3 {
			name := strings.TrimSpace(strings.ToValidUTF8(string(b), ""))
			if name != "" {
				links.WithLabelValues(a[1], name).Set(1)
			}
		}
		return nil
	})
	if err == nil {
		r.MustRegister(links)
	}
}

type node struct {
	At    int64
	Up    bool
	Links map[string][]string
}
type network struct {
	sync.Mutex
	Nodes map[string]node
}

func (n *network) record(id string, r *p.Registry, ok bool) {
	n.Lock()
	defer n.Unlock()
	x := n.Nodes[id]
	x.At = time.Now().Unix()
	x.Up = ok
	if ok {
		x.Links = map[string][]string{}
		fs, _ := r.Gather()
		for _, f := range fs {
			if f.GetName() == "huawei_lldp_neighbor" {
				for _, m := range f.Metric {
					var port, remote string
					for _, l := range m.Label {
						switch l.GetName() {
						case "local_port":
							port = l.GetValue()
						case "remote":
							remote = l.GetValue()
						}
					}
					x.Links[remote] = append(x.Links[remote], port)
				}
			}
		}
	}
	n.Nodes[id] = x
}

//go:embed topology.html
var page []byte

func topology(mux *http.ServeMux, ds map[string]Device) *network {
	n := &network{Nodes: map[string]node{}}
	for id := range ds {
		n.Nodes[id] = node{}
	}
	mux.HandleFunc("GET /topology", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /network", func(w http.ResponseWriter, _ *http.Request) {
		n.Lock()
		data, _ := json.Marshal(n.Nodes)
		n.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(data)
	})
	return n
}
