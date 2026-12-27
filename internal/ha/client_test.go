package ha_test

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/dowhaus/hasync/internal/ha"
)

func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	if _, err := ha.NewClient("", "tok"); err == nil {
		t.Fatal("expected error for empty url")
	}
	if _, err := ha.NewClient("ftp://ha.local", "tok"); err == nil {
		t.Fatal("expected error for non-http scheme")
	}
	if _, err := ha.NewClient("http://ha.local", " "); err == nil {
		t.Fatal("expected error for empty token")
	}
	c, err := ha.NewClient("https://ha.local", "tok", ha.WithHTTPClient(&http.Client{}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("unexpected close error on unconnected client: %v", err)
	}
}

func TestClientWebSocketAndREST(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/states" {
			if r.Header.Get("Authorization") != "Bearer test-token" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"entity_id":"sensor.dead","attributes":{"restored":true}}]`))
			return
		}
		if r.URL.Path == "/api/config/config_entries/flow" && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"flow_id":"f1","type":"form","step_id":"user","data_schema":[{"name":"host"}]}`))
			return
		}
		if r.URL.Path == "/api/config/config_entries/flow/f1" {
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"flow_id":"f1","type":"create_entry"}`))
			return
		}
		if r.URL.Path == "/api/config/config_entries/subentries/flow" && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"flow_id":"sf1","type":"form","step_id":"init","data_schema":[{"name":"model","default":"jarvis"}]}`))
			return
		}
		if r.URL.Path == "/api/config/config_entries/subentries/flow/sf1" {
			if r.Method == http.MethodDelete {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"flow_id":"sf1","type":"create_entry"}`))
			return
		}
		if r.URL.Path != "/api/websocket" {
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()

		ctx := r.Context()
		_ = wsjson.Write(ctx, conn, map[string]any{"type": "auth_required"})
		var auth map[string]any
		if err := wsjson.Read(ctx, conn, &auth); err != nil {
			return
		}
		if auth["access_token"] != "test-token" {
			_ = wsjson.Write(ctx, conn, map[string]any{"type": "auth_invalid", "message": "bad token"})
			return
		}
		_ = wsjson.Write(ctx, conn, map[string]any{"type": "auth_ok"})

		for {
			var req map[string]any
			if err := wsjson.Read(ctx, conn, &req); err != nil {
				return
			}
			id := req["id"]
			msgType, _ := req["type"].(string)
			switch msgType {
			case "assist_pipeline/pipeline/list":
				// Send an unsolicited event first to test ID filtering.
				_ = wsjson.Write(ctx, conn, map[string]any{"id": 9999, "type": "event"})
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": map[string]any{
						"preferred_pipeline": "p1",
						"pipelines": []map[string]any{
							{"id": "p1", "name": "Default", "language": "en", "conversation_engine": "conversation.home_assistant", "conversation_language": "en"},
						},
					},
				})
			case "assist_pipeline/pipeline/create":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": map[string]any{"id": "p2", "name": req["name"], "language": req["language"], "conversation_engine": req["conversation_engine"], "conversation_language": req["conversation_language"]},
				})
			case "assist_pipeline/pipeline/update":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": map[string]any{"id": req["pipeline_id"], "name": req["name"], "language": req["language"], "conversation_engine": req["conversation_engine"], "conversation_language": req["conversation_language"]},
				})
			case "assist_pipeline/pipeline/set_preferred", "homeassistant/expose_entity", "config/entity_registry/update", "config/device_registry/update":
				_ = wsjson.Write(ctx, conn, map[string]any{"id": id, "type": "result", "success": true})
			case "config_entries/get":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": []map[string]any{{"entry_id": "e1", "domain": "litellm", "title": "llm.dowhaus.com", "state": "loaded"}},
				})
			case "config_entries/flow/progress":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": []map[string]any{{
						"flow_id": "f1", "handler": "enphase_envoy", "step_id": "user",
						"context": map[string]any{
							"source":             "zeroconf",
							"title_placeholders": map[string]string{"name": "Envoy 123"},
						},
					}},
				})
			case "config_entries/ignore_flow":
				_ = wsjson.Write(ctx, conn, map[string]any{"id": id, "type": "result", "success": true})
			case "config_entries/subentries/list":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": []map[string]any{{"subentry_id": "s1", "subentry_type": "conversation", "title": "jarvis"}},
				})
			case "config/entity_registry/list":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": []map[string]any{{"entity_id": "light.kitchen", "platform": "hue"}},
				})
			case "config/entity_registry/get":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": map[string]any{"entity_id": req["entity_id"], "platform": "hue", "aliases": []string{"Kitchen"}},
				})
			case "config/device_registry/list":
				_ = wsjson.Write(ctx, conn, map[string]any{
					"id": id, "type": "result", "success": true,
					"result": []map[string]any{{"id": "d1", "area_id": "kitchen"}},
				})
			case "config/entity_registry/remove":
				if req["entity_id"] == "fail.me" {
					_ = wsjson.Write(ctx, conn, map[string]any{
						"id": id, "type": "result", "success": false,
						"error": map[string]any{"code": "not_found", "message": "missing"},
					})
					continue
				}
				if req["entity_id"] == "fail.noerr" {
					_ = wsjson.Write(ctx, conn, map[string]any{"id": id, "type": "result", "success": false})
					continue
				}
				_ = wsjson.Write(ctx, conn, map[string]any{"id": id, "type": "result", "success": true})
			}
		}
	}))
	defer srv.Close()

	c, err := ha.NewClient(srv.URL, "test-token", ha.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()

	ctx := context.Background()
	list, err := c.ListPipelines(ctx)
	if err != nil || len(list.Pipelines) != 1 {
		t.Fatalf("ListPipelines failed: list=%+v err=%v", list, err)
	}
	created, err := c.CreatePipeline(ctx, ha.PipelineInput{Name: "New", Language: "en", ConversationEngine: "c", ConversationLanguage: "en"})
	if err != nil || created.ID != "p2" {
		t.Fatalf("CreatePipeline failed: %+v err=%v", created, err)
	}
	updated, err := c.UpdatePipeline(ctx, "p2", ha.PipelineInput{Name: "New", Language: "en", ConversationEngine: "c", ConversationLanguage: "en"})
	if err != nil || updated.ID != "p2" {
		t.Fatalf("UpdatePipeline failed: %+v err=%v", updated, err)
	}
	if err := c.SetPreferredPipeline(ctx, "p2"); err != nil {
		t.Fatalf("SetPreferredPipeline failed: %v", err)
	}
	entities, err := c.ListEntities(ctx)
	if err != nil || len(entities) != 1 {
		t.Fatalf("ListEntities failed: %+v err=%v", entities, err)
	}
	ent, err := c.GetEntity(ctx, "light.kitchen")
	if err != nil || ent.EntityID != "light.kitchen" || len(ent.Aliases) != 1 {
		t.Fatalf("GetEntity failed: %+v err=%v", ent, err)
	}
	if err := c.ExposeEntities(ctx, []string{"conversation"}, []string{"light.kitchen"}, true); err != nil {
		t.Fatalf("ExposeEntities failed: %v", err)
	}
	if err := c.UpdateEntityAliases(ctx, "light.kitchen", nil); err != nil {
		t.Fatalf("UpdateEntityAliases failed: %v", err)
	}
	devices, err := c.ListDevices(ctx)
	if err != nil || len(devices) != 1 || devices[0].ID != "d1" {
		t.Fatalf("ListDevices failed: %+v err=%v", devices, err)
	}
	flows, err := c.ListConfigFlowProgress(ctx)
	if err != nil || len(flows) != 1 || flows[0].Title() != "Envoy 123" {
		t.Fatalf("ListConfigFlowProgress failed: %+v err=%v", flows, err)
	}
	if got := (ha.FlowProgress{}).Title(); got != "" {
		t.Fatalf("expected empty title, got %q", got)
	}
	if err := c.IgnoreConfigFlow(ctx, "f1", "Envoy 123"); err != nil {
		t.Fatalf("IgnoreConfigFlow failed: %v", err)
	}
	area := "outside"
	if err := c.UpdateEntityArea(ctx, "light.kitchen", &area); err != nil {
		t.Fatalf("UpdateEntityArea failed: %v", err)
	}
	if err := c.UpdateDeviceArea(ctx, "d1", &area); err != nil {
		t.Fatalf("UpdateDeviceArea failed: %v", err)
	}
	if err := c.RemoveEntity(ctx, "sensor.dead"); err != nil {
		t.Fatalf("RemoveEntity failed: %v", err)
	}
	if err := c.RemoveEntity(ctx, "fail.me"); err == nil || !strings.Contains(err.Error(), "not_found") {
		t.Fatalf("expected not_found error, got %v", err)
	}
	if err := c.RemoveEntity(ctx, "fail.noerr"); err == nil {
		t.Fatal("expected generic failure error")
	}

	states, err := c.ListStates(ctx)
	if err != nil || len(states) != 1 || !states[0].Attributes.Restored {
		t.Fatalf("ListStates failed: %+v err=%v", states, err)
	}
	entries, err := c.ListConfigEntries(ctx, "litellm")
	if err != nil || len(entries) != 1 || entries[0].EntryID != "e1" {
		t.Fatalf("ListConfigEntries failed: %+v err=%v", entries, err)
	}
	cf, err := c.StartConfigFlow(ctx, "wyoming")
	if err != nil || cf.FlowID != "f1" {
		t.Fatalf("StartConfigFlow failed: %+v err=%v", cf, err)
	}
	rcf, err := c.StartReconfigureFlow(ctx, "mealie", "e1")
	if err != nil || rcf.FlowID != "f1" {
		t.Fatalf("StartReconfigureFlow failed: %+v err=%v", rcf, err)
	}
	cfGet, err := c.GetConfigFlow(ctx, "f1")
	if err != nil || cfGet.Type != "create_entry" {
		t.Fatalf("GetConfigFlow failed: %+v err=%v", cfGet, err)
	}
	cfSub, err := c.SubmitConfigFlow(ctx, "f1", map[string]any{"host": "192.168.70.4", "port": 10300})
	if err != nil || cfSub.Type != "create_entry" {
		t.Fatalf("SubmitConfigFlow failed: %+v err=%v", cfSub, err)
	}
	if err := c.AbortConfigFlow(ctx, "f1"); err != nil {
		t.Fatalf("AbortConfigFlow failed: %v", err)
	}
	subs, err := c.ListSubentries(ctx, "e1")
	if err != nil || len(subs) != 1 || subs[0].SubentryID != "s1" {
		t.Fatalf("ListSubentries failed: %+v err=%v", subs, err)
	}
	sf, err := c.StartSubentryFlow(ctx, "e1", "conversation", "s1")
	if err != nil || sf.FlowID != "sf1" {
		t.Fatalf("StartSubentryFlow failed: %+v err=%v", sf, err)
	}
	sfSub, err := c.SubmitSubentryFlow(ctx, "sf1", map[string]any{"model": "jarvis"})
	if err != nil || sfSub.Type != "create_entry" {
		t.Fatalf("SubmitSubentryFlow failed: %+v err=%v", sfSub, err)
	}
	if err := c.AbortSubentryFlow(ctx, "sf1"); err != nil {
		t.Fatalf("AbortSubentryFlow failed: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
}

func TestClientErrorPaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	// Auth failure
	authSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/states" {
			http.Error(w, "nope", http.StatusForbidden)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_required"})
		var msg map[string]any
		_ = wsjson.Read(r.Context(), conn, &msg)
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_invalid", "message": "bad"})
	}))
	defer authSrv.Close()

	c, err := ha.NewClient(authSrv.URL, "bad-token")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.ListPipelines(ctx); err == nil {
		t.Fatal("expected auth_invalid error")
	}
	if _, err := c.ListStates(ctx); err == nil {
		t.Fatal("expected 403 error from ListStates")
	}
	if _, err := c.ListConfigEntries(ctx, "wyoming"); err == nil {
		t.Fatal("expected auth_invalid error from ListConfigEntries")
	}
	if _, err := c.ListSubentries(ctx, "e1"); err == nil {
		t.Fatal("expected auth_invalid error from ListSubentries")
	}
	if _, err := c.StartConfigFlow(ctx, "wyoming"); err == nil {
		t.Fatal("expected error from StartConfigFlow")
	}
	if _, err := c.StartReconfigureFlow(ctx, "mealie", "e1"); err == nil {
		t.Fatal("expected error from StartReconfigureFlow")
	}
	if _, err := c.GetConfigFlow(ctx, "f1"); err == nil {
		t.Fatal("expected error from GetConfigFlow")
	}
	if _, err := c.SubmitConfigFlow(ctx, "f1", map[string]any{"x": 1}); err == nil {
		t.Fatal("expected error from SubmitConfigFlow")
	}
	if _, err := c.SubmitConfigFlow(ctx, "f1", map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("expected json marshal error from SubmitConfigFlow")
	}
	if _, err := c.StartSubentryFlow(ctx, "e1", "conversation", "s1"); err == nil {
		t.Fatal("expected error from StartSubentryFlow")
	}
	if _, err := c.SubmitSubentryFlow(ctx, "sf1", map[string]any{"x": 1}); err == nil {
		t.Fatal("expected error from SubmitSubentryFlow")
	}

	// Unexpected handshake type + bad JSON from /api/states
	weirdSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/states" {
			_, _ = w.Write([]byte("not-json"))
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "something_else"})
	}))
	defer weirdSrv.Close()

	c2, _ := ha.NewClient(weirdSrv.URL, "tok")
	if _, err := c2.ListPipelines(ctx); err == nil {
		t.Fatal("expected unexpected handshake error")
	}
	if _, err := c2.ListStates(ctx); err == nil {
		t.Fatal("expected json decode error")
	}

	// Bad result JSON
	badResultSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_required"})
		var msg map[string]any
		_ = wsjson.Read(r.Context(), conn, &msg)
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_ok"})
		_ = wsjson.Read(r.Context(), conn, &msg)
		_ = wsjson.Write(r.Context(), conn, map[string]any{
			"id": msg["id"], "type": "result", "success": true, "result": json.RawMessage(`"wrong-type"`),
		})
	}))
	defer badResultSrv.Close()

	c3, _ := ha.NewClient(badResultSrv.URL, "tok")
	if _, err := c3.CreatePipeline(ctx, ha.PipelineInput{}); err == nil {
		t.Fatal("expected decode error")
	}
	if err := c3.UpdateEntityAliases(ctx, "a", []string{"b"}); err == nil {
		t.Fatal("expected closed connection error on second call")
	}

	// UpdatePipeline & ListEntities error via closed server
	if _, err := c3.UpdatePipeline(ctx, "1", ha.PipelineInput{}); err == nil {
		t.Fatal("expected UpdatePipeline error")
	}
	if _, err := c3.ListEntities(ctx); err == nil {
		t.Fatal("expected ListEntities error")
	}
	if _, err := c3.GetEntity(ctx, "light.kitchen"); err == nil {
		t.Fatal("expected GetEntity error")
	}

	// Dial error (closed server)
	closedSrv := httptest.NewServer(http.NotFoundHandler())
	closedURL := closedSrv.URL
	closedSrv.Close()
	cClosed, _ := ha.NewClient(closedURL, "tok")
	if _, err := cClosed.ListPipelines(ctx); err == nil {
		t.Fatal("expected dial error")
	}
	if _, err := cClosed.ListStates(ctx); err == nil {
		t.Fatal("expected ListStates dial error")
	}

	// EOF right after WS accept (reading auth_required fails)
	eofHelloSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err == nil {
			_ = conn.CloseNow()
		}
	}))
	defer eofHelloSrv.Close()
	cEOF1, _ := ha.NewClient(eofHelloSrv.URL, "tok")
	if _, err := cEOF1.ListPipelines(ctx); err == nil {
		t.Fatal("expected EOF reading auth_required")
	}

	// EOF right after auth_required (reading auth_ok fails)
	eofAuthSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_required"})
		var msg map[string]any
		_ = wsjson.Read(r.Context(), conn, &msg)
		_ = conn.CloseNow()
	}))
	defer eofAuthSrv.Close()
	cEOF2, _ := ha.NewClient(eofAuthSrv.URL, "tok")
	if _, err := cEOF2.ListPipelines(ctx); err == nil {
		t.Fatal("expected EOF reading auth_ok")
	}

	// ListStates body read error
	errBodyClient := &http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       errReadCloser{},
			}, nil
		}),
	}
	cBodyErr, _ := ha.NewClient("https://ha.local", "tok", ha.WithHTTPClient(errBodyClient))
	if _, err := cBodyErr.ListStates(ctx); err == nil {
		t.Fatal("expected ListStates body read error")
	}
	if _, err := cBodyErr.ListPipelines(ctx); err == nil {
		t.Fatal("expected dial error with failing resp.Body.Close")
	}

	// 101 upgrade with fake ReadWriteCloser that returns auth_required, then fails Write & Close
	wsFailClient := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			sum := sha1.Sum([]byte(r.Header.Get("Sec-WebSocket-Key") + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
			accept := base64.StdEncoding.EncodeToString(sum[:])
			hdr := make(http.Header)
			hdr.Set("Connection", "Upgrade")
			hdr.Set("Upgrade", "websocket")
			hdr.Set("Sec-WebSocket-Accept", accept)
			payload := `{"type":"auth_required"}`
			frame := append([]byte{0x81, byte(len(payload))}, payload...)
			return &http.Response{
				StatusCode: http.StatusSwitchingProtocols,
				Header:     hdr,
				Body:       &failWSReadWriteCloser{data: frame},
			}, nil
		}),
	}
	cWSFail, _ := ha.NewClient("https://ha.local", "tok", ha.WithHTTPClient(wsFailClient))
	if _, err := cWSFail.ListPipelines(ctx); err == nil {
		t.Fatal("expected auth write error")
	}

	// Cancelled context on write after already connected
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_required"})
		var msg map[string]any
		_ = wsjson.Read(r.Context(), conn, &msg)
		_ = wsjson.Write(r.Context(), conn, map[string]any{"type": "auth_ok"})
		_ = wsjson.Read(r.Context(), conn, &msg)
		_ = wsjson.Write(r.Context(), conn, map[string]any{"id": msg["id"], "type": "result", "success": true, "result": map[string]any{}})
	}))
	defer okSrv.Close()

	for range 16 {
		cLoop, dialErr := ha.NewClient(okSrv.URL, "tok")
		if dialErr != nil {
			t.Fatalf("unexpected error connecting: %v", dialErr)
		}
		if _, err := cLoop.ListPipelines(ctx); err != nil {
			t.Fatalf("unexpected error connecting: %v", err)
		}
		cancelCtx, cancel := context.WithCancel(ctx)
		cancel()
		if _, err := cLoop.ListPipelines(cancelCtx); err == nil {
			t.Fatal("expected cancelled context error on call write")
		}
		if _, err := cLoop.ListDevices(cancelCtx); err == nil {
			t.Fatal("expected cancelled context error on ListDevices")
		}
		if _, err := cLoop.ListConfigFlowProgress(cancelCtx); err == nil {
			t.Fatal("expected cancelled context error on ListConfigFlowProgress")
		}
		_ = cLoop.Close()
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReadCloser struct{}

func (errReadCloser) Read([]byte) (int, error) { return 0, errors.New("read failed") }
func (errReadCloser) Close() error             { return errors.New("close failed") }

type failWSReadWriteCloser struct {
	data []byte
	off  int
}

func (f *failWSReadWriteCloser) Read(p []byte) (int, error) {
	if f.off >= len(f.data) {
		return 0, io.EOF
	}
	n := copy(p, f.data[f.off:])
	f.off += n
	return n, nil
}

func (f *failWSReadWriteCloser) Write([]byte) (int, error) { return 0, errors.New("write failed") }
func (f *failWSReadWriteCloser) Close() error              { return errors.New("close failed") }
