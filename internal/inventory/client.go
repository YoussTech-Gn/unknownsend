package inventory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

// Outcome is the stored result of one reservation command.
type Outcome string

const (
	Reserved Outcome = "reserved"
	Refused  Outcome = "refused"
)

// Result is what the receiving side stored for an operation key.
type Result struct {
	OperationKey string  `json:"operation_key"`
	Outcome      Outcome `json:"outcome"`
}

// Client talks to the inventory contract.
type Client struct {
	base *url.URL
	http *http.Client
}

// New returns a client for baseURL.
func New(baseURL string, httpClient *http.Client) (*Client, error) {
	if baseURL == "" {
		return nil, errors.New("inventory base URL is empty")
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{base: parsed, http: httpClient}, nil
}

// Availability returns the units the contract reports for item.
func (c *Client) Availability(ctx context.Context, item string) (int, error) {
	endpoint := c.base.ResolveReference(&url.URL{Path: "/availability"})
	query := endpoint.Query()
	query.Set("item", item)
	endpoint.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return 0, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("availability status %d", resp.StatusCode)
	}
	var body struct {
		Available int `json:"available"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return 0, err
	}
	return body.Available, nil
}

// Reserve sends one reservation command. Retrying with the same operation key
// returns the result already stored for that key.
func (c *Client) Reserve(ctx context.Context, operationKey, item string, quantity int) (Result, error) {
	if operationKey == "" {
		return Result{}, errors.New("operation key is empty")
	}
	if item == "" || quantity < 1 {
		return Result{}, errors.New("reservation needs an item and a positive quantity")
	}
	payload, err := json.Marshal(map[string]any{"item": item, "quantity": quantity})
	if err != nil {
		return Result{}, err
	}
	endpoint := c.base.ResolveReference(&url.URL{Path: "/reservations"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(payload))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Operation-Key", operationKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return Result{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return Result{}, fmt.Errorf("reservation status %d", resp.StatusCode)
	}
	var result Result
	if err := json.Unmarshal(raw, &result); err != nil {
		return Result{}, err
	}
	if result.OperationKey != operationKey {
		return Result{}, fmt.Errorf("reservation result names key %s, want %s", result.OperationKey, operationKey)
	}
	return result, nil
}
