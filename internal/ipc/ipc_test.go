package ipc

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestFrameBoundaries(t *testing.T) {
	for _, n := range []uint32{0, MaxMessage + 1, ^uint32(0)} {
		var b bytes.Buffer
		binary.Write(&b, binary.BigEndian, n)
		var v any
		if readFrame(&b, &v) == nil {
			t.Fatalf("accepted %d", n)
		}
	}
}
func TestFrameRejectsTrailingAndUnknownFields(t *testing.T) {
	for _, s := range []string{`{"ok":true} {}`, `{"unknown":true}`, `{"ok":`} {
		var b bytes.Buffer
		binary.Write(&b, binary.BigEndian, uint32(len(s)))
		b.WriteString(s)
		var v struct {
			OK bool `json:"ok"`
		}
		if readFrame(&b, &v) == nil {
			t.Fatalf("accepted %s", s)
		}
	}
}
func TestFrameRoundtrip(t *testing.T) {
	var b bytes.Buffer
	want := struct {
		A int `json:"a"`
	}{42}
	if e := writeFrame(&b, want); e != nil {
		t.Fatal(e)
	}
	var got struct {
		A int `json:"a"`
	}
	if e := readFrame(&b, &got); e != nil || got != want {
		t.Fatalf("%v %#v", e, got)
	}
}
