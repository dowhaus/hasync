// Package ha provides a WebSocket and REST client for Home Assistant.
package ha

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

const (
	defaultReadLimit   = 64 * 1024 * 1024
	defaultHTTPTimeout = 15 * time.Second
)

// Client is the subset of Home Assistant WebSocket and REST APIs used by hasync.
type Client interface {
	ListPipelines(ctx context.Context) (*PipelineList, error)
	CreatePipeline(ctx context.Context, p PipelineInput) (*Pipeline, error)
	UpdatePipeline(ctx context.Context, id string, p PipelineInput) (*Pipeline, error)
	SetPreferredPipeline(ctx context.Context, id string) error
	ListEntities(ctx context.Context) ([]EntityEntry, error)
	GetEntity(ctx context.Context, entityID string) (*EntityEntry, error)
	ListDevices(ctx context.Context) ([]DeviceEntry, error)
	ExposeEntities(ctx context.Context, assistants []string, entityIDs []string, shouldExpose bool) error
	UpdateEntityAliases(ctx context.Context, entityID string, aliases []string) error
	UpdateEntityArea(ctx context.Context, entityID string, areaID *string) error
	UpdateDeviceArea(ctx context.Context, deviceID string, areaID *string) error
	RemoveEntity(ctx context.Context, entityID string) error
	ListStates(ctx context.Context) ([]EntityState, error)
	ListConfigEntries(ctx context.Context, domain string) ([]ConfigEntry, error)
	ListConfigFlowProgress(ctx context.Context) ([]FlowProgress, error)
	IgnoreConfigFlow(ctx context.Context, flowID, title string) error
	StartConfigFlow(ctx context.Context, handler string) (*FlowResponse, error)
	StartReconfigureFlow(ctx context.Context, handler, entryID string) (*FlowResponse, error)
	GetConfigFlow(ctx context.Context, flowID string) (*FlowResponse, error)
	SubmitConfigFlow(ctx context.Context, flowID string, data map[string]any) (*FlowResponse, error)
	AbortConfigFlow(ctx context.Context, flowID string) error
	ListSubentries(ctx context.Context, entryID string) ([]Subentry, error)
	StartSubentryFlow(ctx context.Context, entryID, subentryType, subentryID string) (*FlowResponse, error)
	SubmitSubentryFlow(ctx context.Context, flowID string, data map[string]any) (*FlowResponse, error)
	AbortSubentryFlow(ctx context.Context, flowID string) error
	Close() error
}

// ConfigEntry represents a Home Assistant config entry from config_entries/get.
type ConfigEntry struct {
	EntryID             string  `json:"entry_id"`
	Domain              string  `json:"domain"`
	Title               string  `json:"title"`
	Source              string  `json:"source,omitempty"`
	State               string  `json:"state"`
	DisabledBy          *string `json:"disabled_by,omitempty"`
	SupportsReconfigure bool    `json:"supports_reconfigure,omitempty"`
}

// FlowProgress represents an active or discovered flow from config_entries/flow/progress.
type FlowProgress struct {
	FlowID  string      `json:"flow_id"`
	Handler string      `json:"handler"`
	StepID  string      `json:"step_id"`
	Context FlowContext `json:"context"`
}

// FlowContext holds metadata for a discovered config flow.
type FlowContext struct {
	Source            string            `json:"source,omitempty"`
	TitlePlaceholders map[string]string `json:"title_placeholders,omitempty"`
}

// Title returns the flow's best human-readable title from title_placeholders.
func (f FlowProgress) Title() string {
	for _, k := range []string{"name", "title", "host"} {
		if v := strings.TrimSpace(f.Context.TitlePlaceholders[k]); v != "" {
			return v
		}
	}
	return ""
}

// Subentry represents a config entry subentry from config_entries/subentries/list.
type Subentry struct {
	SubentryID   string `json:"subentry_id"`
	SubentryType string `json:"subentry_type"`
	Title        string `json:"title"`
}

// FlowResponse represents a Home Assistant config or subentry flow step.
type FlowResponse struct {
	FlowID     string            `json:"flow_id"`
	Type       string            `json:"type"`
	StepID     string            `json:"step_id"`
	Reason     string            `json:"reason,omitempty"`
	DataSchema []FlowField       `json:"data_schema"`
	Errors     map[string]string `json:"errors"`
}

// FlowField describes a single field in a flow's data_schema.
type FlowField struct {
	Name        string                `json:"name"`
	Default     any                   `json:"default,omitempty"`
	Description *FlowFieldDescription `json:"description,omitempty"`
}

// FlowFieldDescription holds optional suggested_value metadata for a flow field.
type FlowFieldDescription struct {
	SuggestedValue any `json:"suggested_value,omitempty"`
}

// PipelineList is returned by assist_pipeline/pipeline/list.
type PipelineList struct {
	Pipelines         []Pipeline `json:"pipelines"`
	PreferredPipeline string     `json:"preferred_pipeline"`
}

// Pipeline represents an Assist pipeline in Home Assistant.
type Pipeline struct {
	ID                   string  `json:"id"`
	Name                 string  `json:"name"`
	Language             string  `json:"language"`
	ConversationEngine   string  `json:"conversation_engine"`
	ConversationLanguage string  `json:"conversation_language"`
	STTEngine            *string `json:"stt_engine"`
	STTLanguage          *string `json:"stt_language"`
	TTSEngine            *string `json:"tts_engine"`
	TTSLanguage          *string `json:"tts_language"`
	TTSVoice             *string `json:"tts_voice"`
	WakeWordEntity       *string `json:"wake_word_entity"`
	WakeWordID           *string `json:"wake_word_id"`
	PreferLocalIntents   bool    `json:"prefer_local_intents"`
}

// PipelineInput holds fields sent to assist_pipeline/pipeline/create and update.
type PipelineInput struct {
	Name                 string  `json:"name"`
	Language             string  `json:"language"`
	ConversationEngine   string  `json:"conversation_engine"`
	ConversationLanguage string  `json:"conversation_language"`
	STTEngine            *string `json:"stt_engine"`
	STTLanguage          *string `json:"stt_language"`
	TTSEngine            *string `json:"tts_engine"`
	TTSLanguage          *string `json:"tts_language"`
	TTSVoice             *string `json:"tts_voice"`
	WakeWordEntity       *string `json:"wake_word_entity"`
	WakeWordID           *string `json:"wake_word_id"`
	PreferLocalIntents   bool    `json:"prefer_local_intents"`
}

// EntityEntry represents an entry from config/entity_registry/list.
type EntityEntry struct {
	EntityID string         `json:"entity_id"`
	Platform string         `json:"platform"`
	Aliases  []string       `json:"aliases"`
	AreaID   *string        `json:"area_id,omitempty"`
	DeviceID *string        `json:"device_id,omitempty"`
	Options  *EntityOptions `json:"options,omitempty"`
}

// DeviceEntry represents an entry from config/device_registry/list.
type DeviceEntry struct {
	ID     string  `json:"id"`
	AreaID *string `json:"area_id,omitempty"`
}

// EntityOptions holds domain-specific entity registry options.
type EntityOptions struct {
	Conversation *ConversationOptions `json:"conversation,omitempty"`
}

// ConversationOptions holds Assist/conversation exposure settings.
type ConversationOptions struct {
	ShouldExpose *bool `json:"should_expose,omitempty"`
}

// EntityState represents an entity state from GET /api/states.
type EntityState struct {
	EntityID   string          `json:"entity_id"`
	Attributes StateAttributes `json:"attributes"`
}

// StateAttributes holds the subset of state attributes inspected by hasync.
type StateAttributes struct {
	Restored bool `json:"restored"`
}

// Option configures NewClient.
type Option func(*client)

// WithHTTPClient overrides the HTTP client used for REST and WebSocket dials.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

type client struct {
	baseURL    *url.URL
	wsURL      string
	token      string
	httpClient *http.Client

	mu     sync.Mutex
	conn   *websocket.Conn
	nextID int64
}

// NewClient constructs a Home Assistant WebSocket and REST client.
func NewClient(baseURL, token string, opts ...Option) (Client, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return nil, errors.New("home assistant URL is required")
	}
	u, err := url.Parse(baseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("invalid home assistant URL %q", baseURL)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, errors.New("home assistant token is required")
	}

	wsScheme := "ws"
	if u.Scheme == "https" {
		wsScheme = "wss"
	}
	wsTarget := url.URL{
		Scheme: wsScheme,
		Host:   u.Host,
		Path:   strings.TrimRight(u.Path, "/") + "/api/websocket",
	}

	c := &client{
		baseURL:    u,
		wsURL:      wsTarget.String(),
		token:      token,
		httpClient: &http.Client{Timeout: defaultHTTPTimeout},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

func (c *client) ListPipelines(ctx context.Context) (*PipelineList, error) {
	var out PipelineList
	if err := c.call(ctx, map[string]any{"type": "assist_pipeline/pipeline/list"}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) CreatePipeline(ctx context.Context, p PipelineInput) (*Pipeline, error) {
	req := pipelinePayload("assist_pipeline/pipeline/create", "", p)
	var out Pipeline
	if err := c.call(ctx, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) UpdatePipeline(ctx context.Context, id string, p PipelineInput) (*Pipeline, error) {
	req := pipelinePayload("assist_pipeline/pipeline/update", id, p)
	var out Pipeline
	if err := c.call(ctx, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func pipelinePayload(msgType, id string, p PipelineInput) map[string]any {
	req := map[string]any{
		"type":                  msgType,
		"name":                  p.Name,
		"language":              p.Language,
		"conversation_engine":   p.ConversationEngine,
		"conversation_language": p.ConversationLanguage,
		"stt_engine":            p.STTEngine,
		"stt_language":          p.STTLanguage,
		"tts_engine":            p.TTSEngine,
		"tts_language":          p.TTSLanguage,
		"tts_voice":             p.TTSVoice,
		"wake_word_entity":      p.WakeWordEntity,
		"wake_word_id":          p.WakeWordID,
		"prefer_local_intents":  p.PreferLocalIntents,
	}
	if id != "" {
		req["pipeline_id"] = id
	}
	return req
}

func (c *client) SetPreferredPipeline(ctx context.Context, id string) error {
	return c.call(ctx, map[string]any{
		"type":        "assist_pipeline/pipeline/set_preferred",
		"pipeline_id": id,
	}, nil)
}

func (c *client) ListEntities(ctx context.Context) ([]EntityEntry, error) {
	var out []EntityEntry
	if err := c.call(ctx, map[string]any{"type": "config/entity_registry/list"}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) GetEntity(ctx context.Context, entityID string) (*EntityEntry, error) {
	var out EntityEntry
	if err := c.call(ctx, map[string]any{
		"type":      "config/entity_registry/get",
		"entity_id": entityID,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) ListDevices(ctx context.Context) ([]DeviceEntry, error) {
	var out []DeviceEntry
	if err := c.call(ctx, map[string]any{"type": "config/device_registry/list"}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) ExposeEntities(ctx context.Context, assistants []string, entityIDs []string, shouldExpose bool) error {
	return c.call(ctx, map[string]any{
		"type":          "homeassistant/expose_entity",
		"assistants":    assistants,
		"entity_ids":    entityIDs,
		"should_expose": shouldExpose,
	}, nil)
}

func (c *client) UpdateEntityAliases(ctx context.Context, entityID string, aliases []string) error {
	if aliases == nil {
		aliases = []string{}
	}
	return c.call(ctx, map[string]any{
		"type":      "config/entity_registry/update",
		"entity_id": entityID,
		"aliases":   aliases,
	}, nil)
}

func (c *client) UpdateEntityArea(ctx context.Context, entityID string, areaID *string) error {
	return c.call(ctx, map[string]any{
		"type":      "config/entity_registry/update",
		"entity_id": entityID,
		"area_id":   areaID,
	}, nil)
}

func (c *client) UpdateDeviceArea(ctx context.Context, deviceID string, areaID *string) error {
	return c.call(ctx, map[string]any{
		"type":      "config/device_registry/update",
		"device_id": deviceID,
		"area_id":   areaID,
	}, nil)
}

func (c *client) RemoveEntity(ctx context.Context, entityID string) error {
	return c.call(ctx, map[string]any{
		"type":      "config/entity_registry/remove",
		"entity_id": entityID,
	}, nil)
}

func (c *client) ListStates(ctx context.Context) ([]EntityState, error) {
	var states []EntityState
	if err := c.doJSON(ctx, http.MethodGet, "/api/states", nil, &states); err != nil {
		return nil, err
	}
	return states, nil
}

func (c *client) ListConfigEntries(ctx context.Context, domain string) ([]ConfigEntry, error) {
	req := map[string]any{"type": "config_entries/get"}
	if domain != "" {
		req["domain"] = domain
	}
	var out []ConfigEntry
	if err := c.call(ctx, req, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) ListConfigFlowProgress(ctx context.Context) ([]FlowProgress, error) {
	var out []FlowProgress
	if err := c.call(ctx, map[string]any{"type": "config_entries/flow/progress"}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) IgnoreConfigFlow(ctx context.Context, flowID, title string) error {
	return c.call(ctx, map[string]any{
		"type":    "config_entries/ignore_flow",
		"flow_id": flowID,
		"title":   title,
	}, nil)
}

func (c *client) StartConfigFlow(ctx context.Context, handler string) (*FlowResponse, error) {
	var out FlowResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/config/config_entries/flow", map[string]any{"handler": handler}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) StartReconfigureFlow(ctx context.Context, handler, entryID string) (*FlowResponse, error) {
	var out FlowResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/config/config_entries/flow", map[string]any{
		"handler":  handler,
		"entry_id": entryID,
		"source":   "reconfigure",
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) GetConfigFlow(ctx context.Context, flowID string) (*FlowResponse, error) {
	var out FlowResponse
	if err := c.doJSON(ctx, http.MethodGet, "/api/config/config_entries/flow/"+url.PathEscape(flowID), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) SubmitConfigFlow(ctx context.Context, flowID string, data map[string]any) (*FlowResponse, error) {
	var out FlowResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/config/config_entries/flow/"+url.PathEscape(flowID), data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) AbortConfigFlow(ctx context.Context, flowID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/config/config_entries/flow/"+url.PathEscape(flowID), nil, nil)
}

func (c *client) ListSubentries(ctx context.Context, entryID string) ([]Subentry, error) {
	var out []Subentry
	if err := c.call(ctx, map[string]any{
		"type":     "config_entries/subentries/list",
		"entry_id": entryID,
	}, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) StartSubentryFlow(ctx context.Context, entryID, subentryType, subentryID string) (*FlowResponse, error) {
	var out FlowResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/config/config_entries/subentries/flow", map[string]any{
		"handler":     []string{entryID, subentryType},
		"subentry_id": subentryID,
	}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) SubmitSubentryFlow(ctx context.Context, flowID string, data map[string]any) (*FlowResponse, error) {
	var out FlowResponse
	if err := c.doJSON(ctx, http.MethodPost, "/api/config/config_entries/subentries/flow/"+url.PathEscape(flowID), data, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *client) AbortSubentryFlow(ctx context.Context, flowID string) error {
	return c.doJSON(ctx, http.MethodDelete, "/api/config/config_entries/subentries/flow/"+url.PathEscape(flowID), nil, nil)
}

func (c *client) doJSON(ctx context.Context, method, path string, reqBody any, out any) error {
	var bodyCloser io.ReadCloser
	if reqBody != nil {
		raw, err := json.Marshal(reqBody)
		if err != nil {
			return fmt.Errorf("encoding %s %s: %w", method, path, err)
		}
		bodyCloser = io.NopCloser(bytes.NewReader(raw))
	}
	target := *c.baseURL
	target.Path = strings.TrimRight(c.baseURL.Path, "/") + path
	req := (&http.Request{
		Method: method,
		URL:    &target,
		Header: make(http.Header),
		Body:   bodyCloser,
	}).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+c.token)
	if reqBody != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := resp.Body.Close(); cerr != nil {
			slog.Debug("closing HTTP response body", "path", path, "err", cerr)
		}
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%s %s returned %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil && len(body) > 0 {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("decoding %s %s: %w", method, path, err)
		}
	}
	return nil
}

func (c *client) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return nil
	}
	err := c.conn.Close(websocket.StatusNormalClosure, "")
	c.conn = nil
	return err
}

type wsEnvelope struct {
	ID      int64           `json:"id,omitempty"`
	Type    string          `json:"type"`
	Message string          `json:"message,omitempty"`
	Success *bool           `json:"success,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *wsError        `json:"error,omitempty"`
}

type wsError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func closeNow(conn *websocket.Conn) {
	if err := conn.CloseNow(); err != nil {
		slog.Debug("closing websocket", "err", err)
	}
}

func (c *client) ensureConnectedLocked(ctx context.Context) (*websocket.Conn, error) {
	if c.conn != nil {
		return c.conn, nil
	}
	conn, resp, err := websocket.Dial(ctx, c.wsURL, &websocket.DialOptions{ //nolint:bodyclose // coder/websocket closes resp.Body internally
		HTTPClient: c.httpClient,
	})
	if err != nil {
		if resp != nil && resp.Body != nil {
			slog.Debug("websocket dial failed", "status", resp.StatusCode)
		}
		return nil, fmt.Errorf("dialing %s: %w", c.wsURL, err)
	}
	conn.SetReadLimit(defaultReadLimit)

	var hello wsEnvelope
	if err := wsjson.Read(ctx, conn, &hello); err != nil {
		closeNow(conn)
		return nil, fmt.Errorf("reading auth_required: %w", err)
	}
	if hello.Type != "auth_required" {
		closeNow(conn)
		return nil, fmt.Errorf("unexpected handshake message type %q", hello.Type)
	}

	if err := wsjson.Write(ctx, conn, map[string]string{
		"type":         "auth",
		"access_token": c.token,
	}); err != nil {
		closeNow(conn)
		return nil, fmt.Errorf("sending auth: %w", err)
	}

	var authResp wsEnvelope
	if err := wsjson.Read(ctx, conn, &authResp); err != nil {
		closeNow(conn)
		return nil, fmt.Errorf("reading auth response: %w", err)
	}
	if authResp.Type != "auth_ok" {
		closeNow(conn)
		return nil, fmt.Errorf("home assistant auth failed (%s): %s", authResp.Type, authResp.Message)
	}

	c.conn = conn
	return conn, nil
}

func (c *client) call(ctx context.Context, req map[string]any, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	conn, err := c.ensureConnectedLocked(ctx)
	if err != nil {
		return err
	}

	c.nextID++
	id := c.nextID
	req["id"] = id

	if err := wsjson.Write(ctx, conn, req); err != nil {
		closeNow(conn)
		c.conn = nil
		return fmt.Errorf("sending %v: %w", req["type"], err)
	}

	for {
		var resp wsEnvelope
		if err := wsjson.Read(ctx, conn, &resp); err != nil {
			closeNow(conn)
			c.conn = nil
			return fmt.Errorf("reading %v response: %w", req["type"], err)
		}
		if resp.ID != id {
			continue
		}
		if resp.Success != nil && !*resp.Success {
			if resp.Error != nil {
				return fmt.Errorf("%v failed (%s): %s", req["type"], resp.Error.Code, resp.Error.Message)
			}
			return fmt.Errorf("%v failed", req["type"])
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decoding %v result: %w", req["type"], err)
			}
		}
		return nil
	}
}
