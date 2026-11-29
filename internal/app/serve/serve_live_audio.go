package serve

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"
	serveshell "github.com/term-llm/term-llm/internal/app/serve/shell"
	"github.com/term-llm/term-llm/internal/live"
	"github.com/term-llm/term-llm/internal/restart"
)

func (s *serveServer) handleLiveSessionAudioRoute(w http.ResponseWriter, r *http.Request) {
	if !s.allowLinkedLiveRequest(w, r) {
		return
	}
	liveID := strings.TrimSpace(r.PathValue("liveID"))
	if liveID == "" {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error", "live session not found")
		return
	}
	s.handleLiveSessionAudio(w, r, liveID)
}

func (s *serveServer) handleLiveSessionAudio(w http.ResponseWriter, r *http.Request, liveID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
		return
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if (origin == "" && fetchSite != "same-origin") || !serveshell.SameOriginRequest(r) {
		writeOpenAIError(w, http.StatusForbidden, "invalid_origin", "live audio must come from the first-party UI origin")
		return
	}
	record, ok := s.lookupLiveSession(liveID)
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error", "live session not found")
		return
	}
	pcmSession, ok := record.claimAudio(r.URL.Query().Get("token"), time.Now())
	if !ok {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_session", "invalid or expired live audio capability")
		return
	}
	defer func() {
		record.releaseAudio()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.stopLiveSession(ctx, liveID, "audio-disconnect")
	}()
	upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	conn.SetReadLimit(liveAudioFrameLimitBytes)
	_ = conn.SetReadDeadline(time.Now().Add(liveAudioPongTimeout))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(liveAudioPongTimeout))
	})
	readErr := readLiveAudioInput(r.Context(), conn, pcmSession, record)

	frames := pcmSession.PCMFrames()
	ping := time.NewTicker(liveAudioPingInterval)
	defer ping.Stop()
	for {
		select {
		case frame, open := <-frames:
			if !open {
				return
			}
			if !writeLiveAudioFrame(conn, record, frame) {
				return
			}
		case <-ping.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(liveAudioWriteTimeout)); err != nil {
				return
			}
		case <-readErr:
			return
		case <-r.Context().Done():
			return
		case <-s.shutdownCh:
			return
		}
	}
}

// readLiveAudioInput forwards browser microphone frames to the provider until
// the socket fails or a frame breaks the PCM framing contract. The returned
// channel carries the terminating error so the writer loop can unwind.
func readLiveAudioInput(ctx context.Context, conn *websocket.Conn, pcmSession live.PCMSession, record *liveSession) <-chan error {
	readErr := make(chan error, 1)
	go func() {
		for {
			messageType, payload, err := conn.ReadMessage()
			if err != nil {
				readErr <- err
				return
			}
			_ = conn.SetReadDeadline(time.Now().Add(liveAudioPongTimeout))
			if messageType != websocket.BinaryMessage || len(payload) == 0 {
				continue
			}
			if len(payload) > liveAudioFrameLimitBytes || len(payload)%2 != 0 {
				readErr <- errors.New("invalid live PCM input frame")
				return
			}
			if err := pcmSession.SendPCM(ctx, payload); err != nil {
				readErr <- err
				return
			}
			record.touch()
		}
	}()
	return readErr
}

// writeLiveAudioFrame sends one provider frame to the browser, split to the
// socket frame limit and kept on 16-bit sample boundaries. It reports false
// once the connection fails, which ends the stream.
func writeLiveAudioFrame(conn *websocket.Conn, record *liveSession, frame live.PCMFrame) bool {
	if frame.Flush {
		if err := writeLiveAudioControl(conn, map[string]string{"type": "interrupt"}); err != nil {
			return false
		}
	}
	audio := completeLivePCMSamples(frame.Audio)
	for len(audio) > 0 {
		size := min(len(audio), liveAudioFrameLimitBytes)
		if size%2 != 0 {
			size--
		}
		if size == 0 {
			break
		}
		_ = conn.SetWriteDeadline(time.Now().Add(liveAudioWriteTimeout))
		err := conn.WriteMessage(websocket.BinaryMessage, audio[:size])
		_ = conn.SetWriteDeadline(time.Time{})
		if err != nil {
			return false
		}
		audio = audio[size:]
		record.touch()
	}
	return true
}

func completeLivePCMSamples(pcm []byte) []byte {
	if len(pcm)%2 != 0 {
		return pcm[:len(pcm)-1]
	}
	return pcm
}

func writeLiveAudioControl(conn *websocket.Conn, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(liveAudioWriteTimeout))
	err = conn.WriteMessage(websocket.TextMessage, payload)
	_ = conn.SetWriteDeadline(time.Time{})
	return err
}

func liveHTTPAudioCapability(r *http.Request) string {
	return strings.TrimSpace(r.Header.Get("X-Term-LLM-Live-Audio-Capability"))
}

// writeLiveAudioSSEEvent emits one named audio event and flushes it. It reports
// false once the client can no longer receive audio.
func writeLiveAudioSSEEvent(w io.Writer, controller *http.ResponseController, event string, data any) bool {
	payload, err := json.Marshal(data)
	if err != nil {
		return false
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return false
	}
	return flushLiveSSEResponse(controller) == nil
}

// writeLiveAudioSSEFrame emits one provider frame as base64 audio events, split
// to the SSE chunk limit and kept on 16-bit sample boundaries. An interrupt
// marker precedes the audio so the browser can drop stale playback first.
func writeLiveAudioSSEFrame(w io.Writer, controller *http.ResponseController, record *liveSession, frame live.PCMFrame) bool {
	if frame.Flush && !writeLiveAudioSSEEvent(w, controller, "interrupt", map[string]any{}) {
		return false
	}
	audio := completeLivePCMSamples(frame.Audio)
	for len(audio) > 0 {
		size := min(len(audio), liveAudioSSEChunkBytes)
		if size%2 != 0 {
			size--
		}
		if size == 0 {
			break
		}
		encoded := base64.StdEncoding.EncodeToString(audio[:size])
		if !writeLiveAudioSSEEvent(w, controller, "audio", map[string]string{"audio": encoded}) {
			return false
		}
		audio = audio[size:]
		record.touch()
	}
	return true
}

// handleLiveSessionAudioOutput streams base64-encoded 24 kHz PCM and interrupt
// markers over an ordinary HTTP response. Unlike WebSocket upgrades, this path
// traverses deployed reverse Hub connectors unchanged.
func (s *serveServer) handleLiveSessionAudioOutput(w http.ResponseWriter, r *http.Request, liveID string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
		return
	}
	record, ok := s.lookupLiveSession(liveID)
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error", "live session not found")
		return
	}
	pcmSession, ok := record.claimAudio(liveHTTPAudioCapability(r), time.Now())
	if !ok {
		writeOpenAIError(w, http.StatusUnauthorized, "invalid_session", "invalid or expired live audio capability")
		return
	}
	defer func() {
		record.releaseAudio()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.stopLiveSession(ctx, liveID, "audio-disconnect")
	}()
	if _, ok := w.(http.Flusher); !ok {
		writeOpenAIError(w, http.StatusInternalServerError, "server_error", "streaming is unsupported")
		return
	}
	flushController := http.NewResponseController(w)
	w = newStreamingResponseWriter(w, serveStreamWriteTimeout)
	restart.Passive(r.Context())
	setSSEHeaders(w)
	w.Header().Set("X-Accel-Buffering", "no")
	if err := flushLiveSSEResponse(flushController); err != nil {
		return
	}
	// A body-bearing first event forces response headers through reverse Hub and
	// other buffering proxies so browser fetch resolves before microphone input.
	if !writeLiveAudioSSEEvent(w, flushController, "ready", map[string]any{}) {
		return
	}

	frames := pcmSession.PCMFrames()
	heartbeat := time.NewTicker(serveEventHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case frame, open := <-frames:
			if !open {
				return
			}
			if !writeLiveAudioSSEFrame(w, flushController, record, frame) {
				return
			}
		case <-heartbeat.C:
			if !writeLiveSSEKeepalive(w, flushController) {
				return
			}
		case <-r.Context().Done():
			return
		case <-s.shutdownCh:
			return
		}
	}
}

// handleLiveSessionAudioInput accepts one finite microphone batch. Browsers
// serialize these small requests; reverse Hub requests therefore never require
// an unsupported infinite or bidirectional upload body.
func (s *serveServer) handleLiveSessionAudioInput(w http.ResponseWriter, r *http.Request, liveID string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
		return
	}
	record, ok := s.lookupLiveSession(liveID)
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error", "live session not found")
		return
	}
	pcmSession, attached := record.attachedAudio()
	if !attached {
		writeOpenAIError(w, http.StatusConflict, "conflict_error", "live audio output is not attached")
		return
	}
	if r.ContentLength > liveAudioFrameLimitBytes {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "live PCM input batch is too large")
		return
	}
	payload, err := io.ReadAll(http.MaxBytesReader(w, r.Body, liveAudioFrameLimitBytes))
	if err != nil {
		writeOpenAIError(w, http.StatusRequestEntityTooLarge, "invalid_request_error", "live PCM input batch is too large")
		return
	}
	if len(payload) == 0 || len(payload)%2 != 0 {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "live PCM input must be non-empty mono int16 data")
		return
	}
	if err := pcmSession.SendPCM(r.Context(), payload); err != nil {
		writeOpenAIError(w, http.StatusBadGateway, "server_error", "could not forward live PCM input: "+err.Error())
		return
	}
	record.touch()
	w.WriteHeader(http.StatusNoContent)
}

func (s *serveServer) handleLiveSessionDiagnostics(w http.ResponseWriter, r *http.Request, liveID string) {
	// Check the opt-in before reading, decoding, or looking up anything:
	// disabled diagnostics have no ingestion or log-processing path.
	if enabled, _ := s.liveDebugOptions(); !enabled {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error", "live session not found")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeOpenAIError(w, http.StatusMethodNotAllowed, "invalid_request_error", "method not allowed")
		return
	}
	record, ok := s.lookupLiveSession(liveID)
	if !ok {
		writeOpenAIError(w, http.StatusNotFound, "invalid_request_error", "live session not found")
		return
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, liveDiagnosticsMaxBytes))
	decoder.DisallowUnknownFields()
	var report liveBrowserDiagnostics
	if err := decoder.Decode(&report); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid live diagnostics report")
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid live diagnostics report")
		return
	}
	if !report.valid() {
		writeOpenAIError(w, http.StatusBadRequest, "invalid_request_error", "invalid live diagnostics report")
		return
	}
	if !record.acceptDiagnostic(time.Now()) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	// All values are fixed-schema booleans, enum values, or validated numbers;
	// browser-provided strings, URLs, transcripts, and tokens are never logged.
	log.Printf("[live browser] live_id=%s seq=%d elapsed_ms=%.0f audio_context=%s stream_open=%t packets_received=%d bytes_received=%d packets_scheduled=%d packets_ended=%d queued_seconds=%.3f underruns=%d flush_interrupt=%d flush_buffer_reset=%d input_packets=%d input_bytes=%d input_queue_drops=%d posts=%d post_errors=%d post_latency_total_ms=%.0f post_latency_max_ms=%.0f post_inflight=%d input_silence_ms=%.0f output_silence_ms=%.0f",
		record.id, report.Sequence, report.ElapsedMS, report.AudioContextState, report.StreamOpen,
		report.PacketsReceived, report.BytesReceived, report.PacketsScheduled, report.PacketsEnded, report.PlaybackQueuedSecs,
		report.Underruns, report.FlushInterrupts, report.FlushBufferResets, report.InputPackets, report.InputBytes, report.InputQueueDrops,
		report.PostCount, report.PostErrors, report.PostLatencyTotalMS, report.PostLatencyMaxMS, report.PostInflight,
		report.InputSilenceMS, report.OutputSilenceMS)
	w.WriteHeader(http.StatusNoContent)
}
