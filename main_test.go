package main

import (
	"context"
	"errors"
	p "github.com/prometheus/client_golang/prometheus"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbe(t *testing.T) {
	h := handler(map[string]Device{"edge": {}, "down": {}}, func(_ context.Context, id string, _ Device, r *p.Registry) error {
		if id == "down" {
			r.MustRegister(p.NewGauge(p.GaugeOpts{Name: "sample", Help: "partial"}))
			return errors.New("timeout")
		}
		r.MustRegister(p.NewGauge(p.GaugeOpts{Name: "sample", Help: "test"}))
		return nil
	})
	for _, tc := range []struct {
		id   string
		code int
		want string
	}{
		{"edge", 200, "sample 0"}, {"down", 200, "huawei_up 0"}, {"unknown", 404, "unknown"}, {"", 404, "unknown"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("GET", "/probe?target="+tc.id, nil))
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) || (tc.id == "down" && strings.Contains(w.Body.String(), "sample")) {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
