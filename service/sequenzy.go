package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const defaultSequenzyEndpoint = "https://api.sequenzy.com/api/v1/transactional/send"

// sequenzyEndpoint is overridable in tests.
var sequenzyEndpoint = defaultSequenzyEndpoint

// SequenzyParams holds parameters for the Sequenzy transactional email service.
type SequenzyParams struct {
	APIToken   string
	From       string
	To         string
	Slug       string
	Subject    string
	Body       string
	Variables  map[string]any
	TrackOpens *bool
	TrackLinks string
}

// SequenzyResponse represents the JSON response from Sequenzy's transactional API.
type SequenzyResponse struct {
	Success     bool   `json:"success"`
	EmailSendID string `json:"emailSendId"`
	Error       string `json:"error"`
}

type sequenzyTrackingSettings struct {
	OpenTracking  *bool `json:"openTracking,omitempty"`
	ClickTracking *bool `json:"clickTracking,omitempty"`
}

type sequenzyRequest struct {
	To               string                    `json:"to"`
	From             string                    `json:"from,omitempty"`
	Slug             string                    `json:"slug,omitempty"`
	Subject          string                    `json:"subject,omitempty"`
	Body             string                    `json:"body,omitempty"`
	Variables        map[string]any            `json:"variables,omitempty"`
	TrackingSettings *sequenzyTrackingSettings `json:"trackingSettings,omitempty"`
}

// Sequenzy sends a transactional email via Sequenzy's HTTP API.
//
//   - https://sequenzy.com/docs/api/transactional
func Sequenzy(params SequenzyParams) (SequenzyResponse, error) {
	var res SequenzyResponse

	apiToken := strings.TrimSpace(params.APIToken)
	if apiToken == "" {
		return res, errors.New("sequenzy API token is required")
	}
	to := strings.TrimSpace(params.To)
	if to == "" {
		return res, errors.New("recipient email address is required")
	}

	var tracking *sequenzyTrackingSettings
	if params.TrackOpens != nil && !*params.TrackOpens {
		disabled := false
		tracking = &sequenzyTrackingSettings{OpenTracking: &disabled}
	}
	if strings.EqualFold(strings.TrimSpace(params.TrackLinks), "None") {
		disabled := false
		if tracking == nil {
			tracking = &sequenzyTrackingSettings{}
		}
		tracking.ClickTracking = &disabled
	}

	payload := sequenzyRequest{
		To:               to,
		From:             strings.TrimSpace(params.From),
		Slug:             strings.TrimSpace(params.Slug),
		Subject:          params.Subject,
		Body:             params.Body,
		Variables:        params.Variables,
		TrackingSettings: tracking,
	}

	rawBody, err := json.Marshal(payload)
	if err != nil {
		return res, fmt.Errorf("marshal sequenzy request: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sequenzyEndpoint, bytes.NewReader(rawBody))
	if err != nil {
		return res, fmt.Errorf("create sequenzy request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiToken)
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return res, fmt.Errorf("send sequenzy request: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return res, fmt.Errorf("read sequenzy response: %w", err)
	}

	_ = json.Unmarshal(respBytes, &res)

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || !res.Success {
		detail := strings.TrimSpace(res.Error)
		if detail == "" {
			detail = strings.TrimSpace(string(respBytes))
		}
		if detail == "" {
			detail = resp.Status
		}
		return res, fmt.Errorf("sequenzy API error (status %d): %s", resp.StatusCode, detail)
	}

	return res, nil
}
