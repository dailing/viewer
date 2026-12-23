package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func nal(kind byte, payload ...byte) []byte {
	return append([]byte{0, 0, 0, 1, kind}, payload...)
}

func TestAnnexBSplitterAccessUnitsAndParameterRepeat(t *testing.T) {
	sps := nal(7, 0x64, 0x00, 0x1f)
	pps := nal(8, 0x68, 0x01)
	idr := nal(5, 0x88, 0x11)
	nonIDR := nal(1, 0x41, 0x22)
	aud := nal(9, 0xf0)
	stream := bytes.Join([][]byte{sps, pps, idr, nonIDR, aud, idr, nonIDR}, nil)
	splitter := newAnnexBSplitter()
	var units [][]byte
	for _, value := range stream {
		emitted, err := splitter.Push([]byte{value})
		if err != nil {
			t.Fatal(err)
		}
		units = append(units, emitted...)
	}
	if final := splitter.Flush(); len(final) > 0 {
		units = append(units, final)
	}
	if len(units) != 3 {
		t.Fatalf("got %d access units, want 3", len(units))
	}
	if !bytes.Contains(units[0], sps) || !bytes.Contains(units[0], pps) || !bytes.Contains(units[0], idr) {
		t.Fatalf("first unit lacks codec parameters: %x", units[0])
	}
	if !bytes.Contains(units[1], nonIDR) {
		t.Fatalf("second unit = %x", units[1])
	}
	if !bytes.Contains(units[2], aud) || !bytes.Contains(units[2], sps) || !bytes.Contains(units[2], pps) || !bytes.Contains(units[2], idr) {
		t.Fatalf("reconnect IDR lacks repeated parameters: %x", units[2])
	}
}

func TestCaptureViewportPreservesAspectAndEvenDimensions(t *testing.T) {
	got := captureViewport(Viewport{Width: 1080, Height: 2400}, 720)
	if got.Width != 324 || got.Height != 720 {
		t.Fatalf("capture viewport = %+v", got)
	}
	original := Viewport{Width: 540, Height: 720}
	if got := captureViewport(original, 720); got != original {
		t.Fatalf("small viewport changed: %+v", got)
	}
}

func TestPhoneStreamTicketUsesCurrentGatewayProtocol(t *testing.T) {
	const streamID = "st_phone_test"
	secret := strings.Repeat("s", 32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/media/ticket" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if body["stream_id"] != streamID || body["publish_key"] != secret || len(body["ticket"]) < 32 {
			t.Errorf("unexpected ticket request: %#v", body)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"expires_in":60}`))
	}))
	defer server.Close()
	stream := &PhoneStream{gatewayURL: server.URL, streamID: streamID, secret: secret, command: &exec.Cmd{}}
	ticket, err := stream.Ticket()
	if err != nil {
		t.Fatal(err)
	}
	if ticket.StreamName != streamID || len(ticket.Ticket) < 32 {
		t.Fatalf("ticket = %+v", ticket)
	}
}

func TestPhoneStreamPublishUsesGatewayCredentials(t *testing.T) {
	const streamID = "st_phone_test"
	secret := strings.Repeat("s", 32)
	received := make(chan []byte, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/media/publish" || r.Header.Get("X-Viewer-Stream") != streamID || r.Header.Get("Authorization") != "Bearer "+secret {
			http.Error(w, "bad publish credentials", http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		kind, data, err := conn.Read(r.Context())
		if err != nil {
			t.Error(err)
			return
		}
		if kind != websocket.MessageBinary {
			t.Errorf("frame kind = %v", kind)
		}
		received <- data
	}))
	defer server.Close()
	stream := &PhoneStream{gatewayURL: server.URL, streamID: streamID, secret: secret}
	ready := make(chan error, 1)
	err := stream.publish(context.Background(), bytes.NewReader(bytes.Join([][]byte{nal(7, 0x64), nal(8, 0x68), nal(5, 0x88), nal(9, 0xf0), nal(1, 0x41)}, nil)), make(chan struct{}), func(err error) { ready <- err })
	if err != nil {
		t.Fatal(err)
	}
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-received:
		if !bytes.Contains(data, nal(5, 0x88)) {
			t.Fatalf("published access unit = %x", data)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for published access unit")
	}
}

func TestDirectionGesture(t *testing.T) {
	viewport := Viewport{Width: 1080, Height: 2400}
	x, y, endX, endY, err := directionGesture(viewport, "up")
	if err != nil || x != 540 || endX != 540 || y <= endY {
		t.Fatalf("up gesture = %d,%d -> %d,%d, %v", x, y, endX, endY, err)
	}
	if _, _, _, _, err := directionGesture(viewport, "diagonal"); err == nil {
		t.Fatal("invalid direction accepted")
	}
}
