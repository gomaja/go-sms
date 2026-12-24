// SPDX-License-Identifier: MIT

package sms_test

import (
	"bytes"
	"sync"
	"testing"

	"github.com/gomaja/go-sms"
	"github.com/gomaja/go-sms/encoding/tpdu"
)

// TS 23.040 §§9.2.3.24.3 and 9.2.3.24.4 identify an application by
// address and port. The same port IE must be present in every segment.
func TestCollectorApplicationPorts(t *testing.T) {
	headers := []tpdu.UserDataHeader{
		nil,
		{{ID: 4, Data: []byte{240, 241}}},
		{{ID: 4, Data: []byte{240, 242}}},
		{{ID: 4, Data: []byte{241, 241}}},
		{{ID: 5, Data: []byte{0, 240, 0, 241}}},
		{{ID: 5, Data: []byte{0, 0, 0, 0}}},
	}
	for i, a := range headers {
		for _, b := range headers[i+1:] {
			p := deliverSegment("123", 42, 2, 1, "A")
			q := deliverSegment("123", 42, 2, 2, "B")
			p.UDH = append(p.UDH, a...)
			q.UDH = append(q.UDH, b...)
			if sms.IsCompleteMessage([]*tpdu.TPDU{p, q}) {
				t.Errorf("matched ports %v and %v", a, b)
			}
			c := sms.NewCollector(sms.WithReassemblyTimeout(0))
			for _, part := range []*tpdu.TPDU{p, q} {
				if parts, err := c.Collect(part); err != nil || parts != nil {
					t.Errorf("mixed ports %v and %v: %v, %v", a, b, parts, err)
				}
			}
			// A later reserved value is ignored. The valid port still wins.
			q.UDH = append(q.UDH[:1], a...)
			q.UDH = append(q.UDH, tpdu.InformationElement{ID: 4, Data: []byte{1, 2}})
			parts, err := c.Collect(q)
			if err != nil || !sms.IsCompleteMessage(parts) {
				t.Errorf("lost matching segments: %v", err)
			}
			c.Close()
		}
	}
}

func TestTemplateOptionSnapshot(t *testing.T) {
	p := deliverSegment("123", 42, 2, 1, "A")
	p.SetUDH(tpdu.UserDataHeader{{ID: 4, Data: []byte{240, 241}}})
	option := sms.WithTemplate(*p)
	p.UDH[0].Data[0] = 242
	p.UDH[0].ID = 5
	out, err := sms.Encode([]byte("X"), option)
	if err != nil || len(out) != 1 || len(out[0].UDH) != 1 || out[0].UDH[0].ID != 4 ||
		!bytes.Equal(out[0].UDH[0].Data, []byte{240, 241}) {
		t.Fatalf("template changed after option creation: %v, %v", out, err)
	}
}

// Return the input buffer to its producer while other goroutines consume
// disjoint segments. Both single and multipart outputs must own their bytes.
func TestConcurrentSegmentOwnership(t *testing.T) {
	for _, n := range []int{1, 140, 141, 500} {
		src := bytes.Repeat([]byte{0x41}, n)
		p := tpdu.TPDU{DCS: tpdu.Dcs8BitData}
		parts, err := p.Segment(src)
		if err != nil {
			t.Fatal(err)
		}
		clear(src)
		var wg sync.WaitGroup
		for i := range parts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j, b := range parts[i].UD {
					if b != 0x41 {
						t.Errorf("part %d byte %d changed", i, j)
						return
					}
					parts[i].UD[j] = 0xff
				}
			}()
		}
		wg.Wait()
		if !bytes.Equal(src, make([]byte, n)) {
			t.Fatal("segment writes reached source")
		}
	}
}
