package main

import (
	s "github.com/gosnmp/gosnmp"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSNMP(t *testing.T) {
	conn, e := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	go func() {
		buf := make([]byte, 4096)
		decoder := &s.GoSNMP{}
		for {
			n, a, e := conn.ReadFromUDP(buf)
			if e != nil {
				return
			}
			pkt, e := decoder.SnmpDecodePacket(buf[:n])
			if e != nil {
				return
			}
			v := pkt.Variables[0]
			if pkt.PDUType == s.GetRequest {
				v.Type = s.TimeTicks
				v.Value = uint32(12300)
			} else if strings.HasSuffix(v.Name, ".99") {
				v.Type = s.EndOfMibView
				v.Value = nil
			} else {
				v.Name += ".99"
				if strings.Contains(v.Name, ".2.2.1.8.") {
					v.Type = s.Integer
					v.Value = 1
				} else {
					v.Type = s.Counter64
					v.Value = uint64(9876)
				}
			}
			pkt.PDUType = s.GetResponse
			pkt.Variables = []s.SnmpPDU{v}
			data, e := pkt.MarshalMsg()
			if e != nil {
				return
			}
			conn.WriteToUDP(data, a)
		}
	}()
	t.Setenv("EDGE_COMMUNITY", "test")
	t.Setenv("CORE_COMMUNITY", "test")
	path := t.TempDir() + "/devices.yml"
	if e := os.WriteFile(path, []byte("edge:\n  ip: 127.0.0.1\n  community_env: EDGE_COMMUNITY\n"), 0600); e != nil {
		t.Fatal(e)
	}
	ds, e := config(path)
	if e != nil {
		t.Fatal(e)
	}
	d := ds["edge"]
	d.Port = uint16(conn.LocalAddr().(*net.UDPAddr).Port)
	ds["edge"] = d
	w := httptest.NewRecorder()
	handler(ds, collect).ServeHTTP(w, httptest.NewRequest("GET", "/probe?target=edge", nil))
	for _, want := range []string{"huawei_up 1", "huawei_uptime_seconds 123", `receive_bytes_total{if_index="99"} 9876`, `oper_status{if_index="99"} 1`, `transmit_bytes_total{if_index="99"} 9876`} {
		if !strings.Contains(w.Body.String(), want) {
			t.Fatal(w.Body.String())
		}
	}
}
