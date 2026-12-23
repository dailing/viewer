package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

type VideoSettings struct {
	MaxSize     int `json:"max_size"`
	BitrateKbps int `json:"bitrate_kbps"`
}

func (v VideoSettings) signature() string {
	return fmt.Sprintf("%d:%d", v.MaxSize, v.BitrateKbps)
}

func normalizedVideo(value map[string]any) VideoSettings {
	settings := VideoSettings{MaxSize: intField(value, "max_size"), BitrateKbps: intField(value, "bitrate_kbps")}
	if settings.MaxSize == 0 {
		settings.MaxSize = 720
	}
	if settings.MaxSize < 360 || settings.MaxSize > 2160 {
		settings.MaxSize = 720
	}
	if settings.BitrateKbps == 0 {
		settings.BitrateKbps = 4000
	}
	if settings.BitrateKbps < 500 || settings.BitrateKbps > 20000 {
		settings.BitrateKbps = 4000
	}
	return settings
}

func captureViewport(viewport Viewport, maximum int) Viewport {
	longest := max(viewport.Width, viewport.Height)
	if longest <= maximum {
		return viewport
	}
	scale := float64(maximum) / float64(longest)
	width := int(float64(viewport.Width)*scale) &^ 1
	height := int(float64(viewport.Height)*scale) &^ 1
	return Viewport{Width: max(width, 2), Height: max(height, 2)}
}

type PhoneStream struct {
	deviceID   string
	serial     string
	gatewayURL string
	adbPath    string

	mu        sync.Mutex
	streamID  string
	secret    string
	signature string
	command   *exec.Cmd
	cancel    context.CancelFunc
	done      chan struct{}
	lastErr   error
}

func NewPhoneStream(deviceID, serial, gatewayURL, adbPath string) *PhoneStream {
	return &PhoneStream{deviceID: deviceID, serial: serial, gatewayURL: strings.TrimRight(gatewayURL, "/"), adbPath: adbPath}
}

func (s *PhoneStream) Ensure(settings VideoSettings, viewport Viewport) error {
	signature := settings.signature() + fmt.Sprintf(":%dx%d", viewport.Width, viewport.Height)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.signature == signature && s.command != nil {
		return nil
	}
	s.stopLocked()
	if s.streamID == "" {
		id, err := randomToken("st_", 18)
		if err != nil {
			return err
		}
		s.streamID = strings.ToLower(id)
		s.secret, err = randomToken("", 32)
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	capture := captureViewport(viewport, settings.MaxSize)
	recordCommand := fmt.Sprintf("while true; do screenrecord --time-limit 180 --size %dx%d --bit-rate %d --output-format=h264 -; sleep 1; done", capture.Width, capture.Height, settings.BitrateKbps*1000)
	args := []string{"-s", s.serial, "exec-out", "sh", "-c", recordCommand}
	adbPath := s.adbPath
	if adbPath == "" {
		adbPath = "adb"
	}
	command := exec.CommandContext(ctx, adbPath, args...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		return errorf("stream_start_failed", "could not open screenrecord output: %v", err)
	}
	stderr := &limitedBuffer{max: 16 * 1024}
	command.Stderr = stderr
	if err := command.Start(); err != nil {
		cancel()
		return errorf("stream_start_failed", "could not start screenrecord: %v", err)
	}
	done := make(chan struct{})
	s.signature = signature
	s.command = command
	s.cancel = cancel
	s.done = done
	s.lastErr = nil
	ready := make(chan error, 1)
	var readyOnce sync.Once
	notifyReady := func(err error) { readyOnce.Do(func() { ready <- err }) }
	go func() {
		publishErr := s.publish(ctx, stdout, done, notifyReady)
		notifyReady(publishErr)
		if publishErr != nil {
			cancel()
		}
		waitErr := command.Wait()
		s.mu.Lock()
		s.command = nil
		if ctx.Err() == nil {
			message := cleanText(stderr.buffer.String(), 600)
			if publishErr != nil {
				s.lastErr = publishErr
			} else if waitErr != nil {
				if message == "" {
					message = waitErr.Error()
				}
				s.lastErr = errorf("stream_ended", "screenrecord stopped: %s", message)
			}
		}
		s.mu.Unlock()
		close(done)
	}()
	select {
	case err := <-ready:
		if err != nil {
			s.stopLocked()
			return err
		}
		return nil
	case <-time.After(10 * time.Second):
		s.stopLocked()
		return errorf("stream_start_timeout", "timed out connecting to Viewer media plane")
	}
}

func (s *PhoneStream) publish(ctx context.Context, stdout io.Reader, done chan struct{}, notifyReady func(error)) error {
	wsURL := "ws" + strings.TrimPrefix(s.gatewayURL, "http") + "/api/media/publish"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		CompressionMode: websocket.CompressionDisabled,
		HTTPHeader:      http.Header{"Authorization": {"Bearer " + s.secret}, "X-Viewer-Stream": {s.streamID}},
	})
	if err != nil {
		return errorf("media_publish_failed", "could not connect media publisher: %v", err)
	}
	defer conn.Close(websocket.StatusNormalClosure, "")
	notifyReady(nil)
	closed := make(chan struct{})
	defer close(closed)
	go func() {
		select {
		case <-done:
		case <-closed:
		}
		_ = conn.Close(websocket.StatusGoingAway, "capture ended")
	}()
	splitter := newAnnexBSplitter()
	buffer := make([]byte, 64*1024)
	for {
		count, readErr := stdout.Read(buffer)
		if count > 0 {
			units, splitErr := splitter.Push(buffer[:count])
			if splitErr != nil {
				return splitErr
			}
			for _, unit := range units {
				if err := conn.Write(ctx, websocket.MessageBinary, unit); err != nil {
					return err
				}
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if unit := splitter.Flush(); len(unit) > 0 {
					return conn.Write(ctx, websocket.MessageBinary, unit)
				}
				return nil
			}
			return readErr
		}
	}
}

func (s *PhoneStream) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopLocked()
}

func (s *PhoneStream) stopLocked() {
	if s.cancel != nil {
		s.cancel()
	}
	s.command = nil
	s.cancel = nil
	s.signature = ""
	s.done = nil
}

func (s *PhoneStream) Status() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.command != nil, adbCommandError(s.lastErr)
}

type mediaTicket struct {
	StreamName string
	Ticket     string
	ExpiresAt  time.Time
}

func (s *PhoneStream) Ticket() (*mediaTicket, error) {
	s.mu.Lock()
	streamID, secret := s.streamID, s.secret
	running := s.command != nil
	lastErr := s.lastErr
	s.mu.Unlock()
	if !running {
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, errorf("stream_offline", "video stream is not running")
	}
	ticket, err := randomToken("", 32)
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(map[string]any{"stream_id": streamID, "publish_key": secret, "ticket": ticket})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, s.gatewayURL+"/api/media/ticket", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, errorf("media_ticket_failed", "could not obtain media ticket: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		message, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return nil, errorf("media_ticket_failed", "media ticket failed: HTTP %d %s", response.StatusCode, cleanText(string(message), 300))
	}
	return &mediaTicket{StreamName: streamID, Ticket: ticket, ExpiresAt: time.Now().Add(time.Minute)}, nil
}

type annexBSplitter struct {
	buffer     bytes.Buffer
	current    []byte
	hasVCL     bool
	currentSPS bool
	currentPPS bool
	sps        []byte
	pps        []byte
}

func newAnnexBSplitter() *annexBSplitter { return &annexBSplitter{} }

func (s *annexBSplitter) Push(data []byte) ([][]byte, error) {
	s.buffer.Write(data)
	if s.buffer.Len()+len(s.current) > 16*1024*1024 {
		s.buffer.Reset()
		s.current = nil
		s.hasVCL = false
		s.currentSPS = false
		s.currentPPS = false
		return nil, errorf("invalid_stream", "H.264 access unit exceeded 16 MiB")
	}
	var units [][]byte
	for {
		start, prefix := findStartCode(s.buffer.Bytes(), 0)
		if start < 0 {
			if s.buffer.Len() > 3 {
				keep := append([]byte(nil), s.buffer.Bytes()[s.buffer.Len()-3:]...)
				s.buffer.Reset()
				s.buffer.Write(keep)
			}
			break
		}
		next, _ := findStartCode(s.buffer.Bytes(), start+prefix)
		if next < 0 {
			break
		}
		nal := append([]byte(nil), s.buffer.Bytes()[start:next]...)
		s.buffer.Next(next)
		nalType, err := nalUnitType(nal)
		if err != nil {
			continue
		}
		if (nalType == 9 || isVCL(nalType)) && s.hasVCL {
			units = append(units, append([]byte(nil), s.current...))
			s.current = nil
			s.hasVCL = false
			s.currentSPS = false
			s.currentPPS = false
		}
		switch nalType {
		case 7:
			s.sps = append(s.sps[:0], nal...)
			s.currentSPS = true
		case 8:
			s.pps = append(s.pps[:0], nal...)
			s.currentPPS = true
		}
		if nalType == 5 {
			if !s.currentSPS && len(s.sps) > 0 {
				s.current = append(s.current, s.sps...)
				s.currentSPS = true
			}
			if !s.currentPPS && len(s.pps) > 0 {
				s.current = append(s.current, s.pps...)
				s.currentPPS = true
			}
		}
		s.current = append(s.current, nal...)
		if isVCL(nalType) {
			s.hasVCL = true
		}
	}
	return units, nil
}

func (s *annexBSplitter) Flush() []byte {
	if len(s.current) == 0 || !s.hasVCL {
		s.current = nil
		s.hasVCL = false
		return nil
	}
	unit := append([]byte(nil), s.current...)
	s.current = nil
	s.hasVCL = false
	s.currentSPS = false
	s.currentPPS = false
	return unit
}

func findStartCode(data []byte, offset int) (int, int) {
	for index := max(offset, 0); index+3 <= len(data); index++ {
		if data[index] == 0 && data[index+1] == 0 {
			if data[index+2] == 1 {
				return index, 3
			}
			if index+4 <= len(data) && data[index+2] == 0 && data[index+3] == 1 {
				return index, 4
			}
		}
	}
	return -1, 0
}

func nalUnitType(nal []byte) (byte, error) {
	_, prefix := findStartCode(nal, 0)
	if prefix == 0 || prefix >= len(nal) {
		return 0, fmt.Errorf("missing NAL payload")
	}
	return nal[prefix] & 0x1f, nil
}

func isVCL(nalType byte) bool { return nalType >= 1 && nalType <= 5 }
