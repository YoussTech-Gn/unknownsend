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
	"strconv"
)

// Outcome is the stored result of one order command.
type Outcome string

const (
	Received Outcome = "received"
	Refused  Outcome = "refused"
)

// Result is what the receiving side stored for an operation key.
type Result struct {
	Outcome Outcome `json:"outcome"`
	Order   string  `json:"order,omitempty"`
	Reason  string  `json:"reason,omitempty"`
}

// Availability is the stock hint for one item. IsPromise is always false.
type Availability struct {
	Item      int64 `json:"item"`
	OnHand    int64 `json:"onHand"`
	IsPromise bool  `json:"isPromise"`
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

// Availability returns the contract hint for item.
func (c *Client) Availability(ctx context.Context, item int64) (Availability, error) {
	endpoint := c.base.ResolveReference(&url.URL{Path: "/items/" + strconv.FormatInt(item, 10) + "/availability"})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return Availability{}, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return Availability{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Availability{}, fmt.Errorf("availability status %d", resp.StatusCode)
	}
	var body Availability
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return Availability{}, err
	}
	if body.IsPromise {
		return Availability{}, errors.New("availability claimed a promise")
	}
	return body, nil
}

// PlaceOrder records one order. Retrying with the same operation key returns
// the result already stored for that key.
func (c *Client) PlaceOrder(ctx context.Context, operationKey string, item int64, quantity int64) (Result, error) {
	if operationKey == "" {
		return Result{}, errors.New("operation key is empty")
	}
	payload, err := json.Marshal(map[string]any{"item": item, "quantity": quantity})
	if err != nil {
		return Result{}, err
	}
	endpoint := c.base.ResolveReference(&url.URL{Path: "/orders"})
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
		return Result{}, fmt.Errorf("order status %d", resp.StatusCode)
	}
	var result Result
	if err := json.Unmarshal(raw, &result); err != nil {
		return Result{}, err
	}
	if result.Outcome != Received && result.Outcome != Refused {
		return Result{}, fmt.Errorf("order outcome %s", result.Outcome)
	}
	return result, nil
}
