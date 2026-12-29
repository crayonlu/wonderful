package wfprovider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// remoteModelsTimeout bounds the zero-config catalogue probe so an unreachable
// gateway never stalls startup.
const remoteModelsTimeout = 2 * time.Second

var remoteModelsClient = &http.Client{Timeout: remoteModelsTimeout}

// DiscoverRemoteOpenAIModels fetches GET {base}/models from an OpenAI-compatible
// gateway using apiKey as a Bearer token and returns the unique data[].id values
// in gateway order. It never returns or logs the key; a failed probe is reported
// to the caller, which keeps the existing zero-config defaults (0861).
func DiscoverRemoteOpenAIModels(ctx context.Context, baseURL, apiKey string) ([]string, error) {
	endpoint, err := modelsEndpoint(baseURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := remoteModelsClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("remote model catalogue request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("remote model catalogue returned HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("decode remote model catalogue: %w", err)
	}
	ids := make([]string, 0, len(body.Data))
	seen := make(map[string]bool, len(body.Data))
	for _, entry := range body.Data {
		id := strings.TrimSpace(entry.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids, nil
}

// modelsEndpoint appends /models to an OpenAI-compatible base URL unless the
// base URL already points at the models endpoint.
func modelsEndpoint(baseURL string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("invalid base URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported base URL scheme %q", u.Scheme)
	}
	if strings.HasSuffix(u.Path, "/models") {
		return trimmed, nil
	}
	return trimmed + "/models", nil
}
