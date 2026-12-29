package main

import (
	s "github.com/gosnmp/gosnmp"
	p "github.com/prometheus/client_golang/prometheus"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fixture struct{}

func (fixture) BulkWalk(root string, fn s.WalkFunc) error {
	if root == neighbor {
		return fn(s.SnmpPDU{Name: root + ".0.14.1", Type: s.OctetString, Value: []byte("core01")})
	}
	return fn(s.SnmpPDU{Name: root + ".22", Type: s.Integer, Value: 47})
}
func TestMonitoring(t *testing.T) {
	r := p.NewRegistry()
	optional(fixture{}, r)
	fs, e := r.Gather()
	if e != nil || len(fs) != 3 {
		t.Fatalf("metrics=%v, error=%v", fs, e)
	}
	for _, f := range fs {
		if f.GetName() != "huawei_lldp_neighbor" && f.Metric[0].GetGauge().GetValue() != 47 {
			t.Fatal(f)
		}
	}
	mux := http.NewServeMux()
	n := topology(mux, map[string]Device{"edge01": {}, "core01": {}})
	for _, ok := range []bool{true, false} {
		n.record("edge01", r, ok)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/network", nil))
		if !strings.Contains(w.Body.String(), `"core01":["14"]`) || n.Nodes["edge01"].Up != ok {
			t.Fatal(w.Body.String())
		}
	}
}
