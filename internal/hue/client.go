package hue

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Client is a minimal CLIP v2 REST client.
//
// The Bridge serves HTTPS with a self-signed certificate. Certificate
// pinning (TOFU at pair time) is planned in DESIGN.md §6; for now we
// skip verification, scoped to the paired Bridge host only.
type Client struct {
	host string
	key  string
	http *http.Client
}

func NewClient(host, key string) *Client {
	return &Client{host: host, key: key, http: insecureHTTPClient()}
}

func insecureHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // Hue self-signed cert; pinning TODO
		},
	}
}

type apiError struct {
	Description string `json:"description"`
}

type apiList[T any] struct {
	Errors []apiError `json:"errors"`
	Data   []T        `json:"data"`
}

func getList[T any](c *Client, path string) ([]T, error) {
	url := "https://" + c.host + path
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("hue-application-key", c.key)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d: %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var list apiList[T]
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("%s: decode: %w", path, err)
	}
	if len(list.Errors) > 0 {
		msgs := make([]string, len(list.Errors))
		for i, e := range list.Errors {
			msgs[i] = e.Description
		}
		return nil, fmt.Errorf("%s: %s", path, strings.Join(msgs, "; "))
	}
	return list.Data, nil
}

// ListRooms returns all rooms on the Bridge.
func (c *Client) ListRooms() ([]Room, error) {
	return getList[Room](c, "/clip/v2/resource/room")
}

// ListLights returns all lights on the Bridge.
func (c *Client) ListLights() ([]Light, error) {
	return getList[Light](c, "/clip/v2/resource/light")
}

// ListDevices returns all device resources (for room -> light resolution).
func (c *Client) ListDevices() ([]Device, error) {
	return getList[Device](c, "/clip/v2/resource/device")
}

// GetBridge returns the Bridge resource (identity/health).
func (c *Client) GetBridge() (*Bridge, error) {
	bridges, err := getList[Bridge](c, "/clip/v2/resource/bridge")
	if err != nil {
		return nil, err
	}
	if len(bridges) == 0 {
		return nil, fmt.Errorf("bridge resource not found")
	}
	return &bridges[0], nil
}
