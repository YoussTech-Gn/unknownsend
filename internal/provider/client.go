// Package provider sends a text message through the WhatsApp Cloud API.
// Tests point BaseURL at a local fake. This package never calls a live provider
// on its own.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Client posts to the send-message endpoint under BaseURL.
type Client struct {
	base    *url.URL
	token   string
	phoneID string
	http    *http.Client
}

// New returns a client. token is the provider access token and is never logged
// by this package.
func New(baseURL, token, phoneID string, httpClient *http.Client) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("provider base URL is empty")
	}
	if token == "" {
		return nil, errors.New("provider token is empty")
	}
	if phoneID == "" {
		return nil, errors.New("provider phone number id is empty")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{base: parsed, token: token, phoneID: phoneID, http: httpClient}, nil
}

// SendText posts one text message to `to`. The returned id is the provider's
// message id when the response includes one.
func (c *Client) SendText(ctx context.Context, to, body string) (string, error) {
	if to == "" || body == "" {
		return "", errors.New("provider send needs a recipient and a body")
	}
	payload, err := json.Marshal(map[string]any{
		"messaging_product": "whatsapp",
		"to":                to,
		"type":              "text",
		"text":              map[string]string{"body": body},
	})
	if err != nil {
		return "", err
	}
	endpoint := c.base.ResolveReference(&url.URL{Path: strings.TrimSuffix(c.base.Path, "/") + "/" + c.phoneID + "/messages"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("provider status %d", resp.StatusCode)
	}
	var parsed struct {
		Messages []struct {
			ID string `json:"id"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", err
	}
	if len(parsed.Messages) == 0 || parsed.Messages[0].ID == "" {
		return "", errors.New("provider response has no message id")
	}
	return parsed.Messages[0].ID, nil
}
