// Copyright 2026 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package arangodb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	arangosrc "github.com/googleapis/mcp-toolbox/internal/sources/arangodb"
	"github.com/googleapis/mcp-toolbox/internal/testutils"
	"github.com/googleapis/mcp-toolbox/tests"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"go.opentelemetry.io/otel/trace/noop"
)

var (
	ArangoDBSourceType = "arangodb"
	ArangoDBHost       = os.Getenv("ARANGODB_HOST")
	ArangoDBPort       = os.Getenv("ARANGODB_PORT")
	ArangoDBDatabase   = os.Getenv("ARANGODB_DATABASE")
	ArangoDBUser       = os.Getenv("ARANGODB_USER")
	ArangoDBPass       = os.Getenv("ARANGODB_PASSWORD")
)

const (
	integrationTestCollection = "McpToolboxArangoIntegrationTest"
	rootPassword              = "playwithdata"
)

func arangoBaseURL(t *testing.T) string {
	t.Helper()
	if ArangoDBHost == "" {
		t.Fatal("'ARANGODB_HOST' not set")
	}
	port := ArangoDBPort
	if port == "" {
		port = "8529"
	}
	return fmt.Sprintf("http://%s:%s", ArangoDBHost, port)
}

func getArangoDBVars(t *testing.T) map[string]any {
	switch "" {
	case ArangoDBDatabase:
		t.Fatal("'ARANGODB_DATABASE' not set")
	case ArangoDBUser:
		t.Fatal("'ARANGODB_USER' not set")
	case ArangoDBPass:
		t.Fatal("'ARANGODB_PASSWORD' not set")
	}
	port := 8529
	if ArangoDBPort != "" {
		var err error
		if _, err = fmt.Sscanf(ArangoDBPort, "%d", &port); err != nil {
			t.Fatalf("invalid ARANGODB_PORT %q: %v", ArangoDBPort, err)
		}
	}
	return map[string]any{
		"type":     ArangoDBSourceType,
		"host":     ArangoDBHost,
		"port":     port,
		"database": ArangoDBDatabase,
		"user":     ArangoDBUser,
		"password": ArangoDBPass,
	}
}

func arangoRequest(t *testing.T, method, path string, body []byte, user, pass string, allowedStatus ...int) []byte {
	t.Helper()
	url := arangoBaseURL(t) + path
	req, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("failed to build request: %v", err)
	}
	req.SetBasicAuth(user, pass)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("request %s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		for _, code := range allowedStatus {
			if resp.StatusCode == code {
				return respBody
			}
		}
		t.Fatalf("request %s %s returned status %d: %s", method, path, resp.StatusCode, string(respBody))
	}
	return respBody
}

func createDatabase(t *testing.T, dbName string) {
	payload, _ := json.Marshal(map[string]string{"name": dbName})
	arangoRequest(t, http.MethodPost, "/_api/database", payload, "root", rootPassword, http.StatusConflict)
}

func seedFixtures(t *testing.T) {
	dbPath := fmt.Sprintf("/_db/%s", ArangoDBDatabase)
	arangoRequest(t, http.MethodPost, dbPath+"/_api/collection", []byte(fmt.Sprintf(`{"name":"%s"}`, integrationTestCollection)), ArangoDBUser, ArangoDBPass, http.StatusConflict)
	query := fmt.Sprintf("FOR doc IN %s REMOVE doc IN %s", integrationTestCollection, integrationTestCollection)
	runAQLHTTP(t, query, nil)
	runAQLHTTP(t, fmt.Sprintf("INSERT {name: 'Alice', status: 'active'} INTO %s", integrationTestCollection), nil)
	runAQLHTTP(t, fmt.Sprintf("INSERT {name: 'Bob', status: 'inactive'} INTO %s", integrationTestCollection), nil)
}

func teardownFixtures(t *testing.T) {
	runAQLHTTP(t, fmt.Sprintf("FOR doc IN %s REMOVE doc IN %s", integrationTestCollection, integrationTestCollection), nil)
	arangoRequest(t, http.MethodDelete, fmt.Sprintf("/_db/%s/_api/collection/%s", ArangoDBDatabase, integrationTestCollection), nil, ArangoDBUser, ArangoDBPass)
}

func runAQLHTTP(t *testing.T, query string, bindVars map[string]any) {
	t.Helper()
	reqBody := map[string]any{"query": query}
	if bindVars != nil {
		reqBody["bindVars"] = bindVars
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("failed to marshal AQL payload: %v", err)
	}
	arangoRequest(t, http.MethodPost, fmt.Sprintf("/_db/%s/_api/cursor", ArangoDBDatabase), payload, ArangoDBUser, ArangoDBPass)
}

func setupArangoDBContainer(ctx context.Context, t *testing.T) func() {
	t.Helper()
	req := testcontainers.ContainerRequest{
		Image:        "arangodb/arangodb:3.12.4",
		ExposedPorts: []string{"8529/tcp"},
		Env: map[string]string{
			"ARANGO_ROOT_PASSWORD": rootPassword,
		},
		WaitingFor: wait.ForLog("ready for business").
			WithStartupTimeout(300 * time.Second),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: req,
		Started:          true,
	})
	if err != nil {
		t.Fatalf("failed to start ArangoDB container: %s", err)
	}
	cleanupFn := func() {
		if err := container.Terminate(context.Background()); err != nil {
			t.Fatalf("failed to terminate container: %s", err)
		}
	}
	host, err := container.Host(ctx)
	if err != nil {
		cleanupFn()
		t.Fatalf("failed to get container host: %s", err)
	}
	port, err := container.MappedPort(ctx, "8529")
	if err != nil {
		cleanupFn()
		t.Fatalf("failed to get mapped port: %s", err)
	}
	ArangoDBHost = host
	ArangoDBPort = port.Port()
	ArangoDBUser = "root"
	ArangoDBPass = rootPassword
	ArangoDBDatabase = "toolbox_integration"
	createDatabase(t, ArangoDBDatabase)
	return cleanupFn
}

func TestArangoDBToolEndpoints(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	t.Cleanup(cancel)

	var containerCleanup func()
	if ArangoDBHost != "" {
		containerCleanup = func() {}
	} else {
		containerCleanup = setupArangoDBContainer(ctx, t)
	}
	t.Cleanup(containerCleanup)

	sourceConfig := getArangoDBVars(t)
	args := []string{"--enable-api"}
	toolsFile := map[string]any{
		"sources": map[string]any{
			"my-arangodb": sourceConfig,
		},
		"tools": map[string]any{
			"my-execute-aql": map[string]any{
				"type":        "arangodb-execute-aql",
				"source":      "my-arangodb",
				"description": "Execute AQL against ArangoDB.",
			},
		},
	}

	cmd, cleanup, err := tests.StartCmd(ctx, toolsFile, args...)
	if err != nil {
		t.Fatalf("command initialization returned an error: %s", err)
	}
	t.Cleanup(cleanup)

	waitCtx, cancelWait := context.WithTimeout(ctx, 30*time.Second)
	defer cancelWait()
	out, err := testutils.WaitForString(waitCtx, regexp.MustCompile(`Server ready to serve`), cmd.Out)
	if err != nil {
		t.Logf("toolbox command logs: \n%s", out)
		t.Fatalf("toolbox didn't start successfully: %s", err)
	}

	seedFixtures(t)
	t.Cleanup(func() { teardownFixtures(t) })

	manifestTcs := []struct {
		name string
		api  string
		want map[string]any
	}{
		{
			name: "get my-execute-aql",
			api:  "http://127.0.0.1:5000/api/tool/my-execute-aql/",
			want: map[string]any{
				"my-execute-aql": map[string]any{
					"description": "Execute AQL against ArangoDB.",
					"parameters": []any{
						map[string]any{
							"name":         "query",
							"type":         "string",
							"required":     true,
							"description":  "A complete AQL query to execute.",
							"authServices": []any{},
						},
						map[string]any{
							"name":                 "bindVars",
							"type":                 "object",
							"required":             false,
							"description":          "Optional AQL bind variables.",
							"authServices":         []any{},
							"additionalProperties": true,
						},
					},
					"authRequired": []any{},
				},
			},
		},
	}
	for _, tc := range manifestTcs {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Get(tc.api)
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("response status code is not 200: got %d", resp.StatusCode)
			}
			var body map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			got, ok := body["tools"]
			if !ok {
				t.Fatalf("unable to find tools in response body")
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}

	invokeTcs := []struct {
		name         string
		requestBody  string
		validateFunc func(t *testing.T, body string)
	}{
		{
			name:        "simple scalar",
			requestBody: `{"query": "RETURN 1"}`,
			validateFunc: func(t *testing.T, body string) {
				if !strings.Contains(body, `"count":1`) || !strings.Contains(body, `"results":[1]`) {
					t.Fatalf("unexpected scalar response: %s", body)
				}
			},
		},
		{
			name:        "large integers",
			requestBody: `{"query": "FOR value IN [9007199254740993, {id: 9223372036854775807, nested: [-9007199254740993]}] RETURN value"}`,
			validateFunc: func(t *testing.T, body string) {
				var result struct {
					Results json.RawMessage `json:"results"`
					Count   int             `json:"count"`
				}
				if err := json.Unmarshal([]byte(body), &result); err != nil {
					t.Fatal(err)
				}
				const want = `[9007199254740993,{"id":9223372036854775807,"nested":[-9007199254740993]}]`
				if result.Count != 2 || string(result.Results) != want {
					t.Fatalf("large integers changed in response: %s", body)
				}
			},
		},
		{
			name: "parameterized read",
			requestBody: fmt.Sprintf(
				`{"query": "FOR doc IN %s FILTER doc.status == @status RETURN doc.name", "bindVars": {"status": "active"}}`,
				integrationTestCollection,
			),
			validateFunc: func(t *testing.T, body string) {
				if !strings.Contains(body, `"Alice"`) || strings.Contains(body, `"Bob"`) {
					t.Fatalf("expected only active fixture rows, got %s", body)
				}
			},
		},
	}
	for _, tc := range invokeTcs {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post("http://127.0.0.1:5000/api/tool/my-execute-aql/invoke", "application/json", bytes.NewBufferString(tc.requestBody))
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				bodyBytes, _ := io.ReadAll(resp.Body)
				t.Fatalf("response status code: got %d: %s", resp.StatusCode, string(bodyBytes))
			}
			var body map[string]any
			if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			got, ok := body["result"].(string)
			if !ok {
				t.Fatalf("unable to find result in response body: %v", body)
			}
			tc.validateFunc(t, got)
		})
	}

	// Mistakes in the query are agent errors: HTTP 200 with ArangoDB's message
	// and error number, so the model can correct the query and retry.
	agentErrorTcs := []struct {
		name        string
		requestBody string
		wantErrNum  string
		wantMessage string
	}{
		{
			name:        "syntax error",
			requestBody: `{"query": "FOR doc IN RETURN doc"}`,
			wantErrNum:  "1501",
			wantMessage: "syntax error",
		},
		{
			name:        "unknown collection",
			requestBody: `{"query": "FOR doc IN NoSuchCollection RETURN doc"}`,
			wantErrNum:  "1203",
			wantMessage: "NoSuchCollection",
		},
		{
			name:        "missing bind variable",
			requestBody: `{"query": "RETURN @missing"}`,
			wantErrNum:  "1551",
			wantMessage: "missing",
		},
		{
			name:        "unused bind variable",
			requestBody: `{"query": "RETURN 1", "bindVars": {"extra": 1}}`,
			wantErrNum:  "1552",
			wantMessage: "extra",
		},
	}
	for _, tc := range agentErrorTcs {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.Post("http://127.0.0.1:5000/api/tool/my-execute-aql/invoke", "application/json", bytes.NewBufferString(tc.requestBody))
			if err != nil {
				t.Fatalf("error when sending a request: %s", err)
			}
			defer resp.Body.Close()
			bodyBytes, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("agent errors must return 200, got %d: %s", resp.StatusCode, bodyBytes)
			}
			// Agent errors are rendered as {"result": "{\"error\": \"...\"}"}.
			var body struct {
				Result string `json:"result"`
			}
			if err := json.Unmarshal(bodyBytes, &body); err != nil {
				t.Fatalf("error parsing response body: %v", err)
			}
			var result struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal([]byte(body.Result), &result); err != nil {
				t.Fatalf("error parsing result %q: %v", body.Result, err)
			}
			msg := result.Error
			if !strings.Contains(msg, tc.wantErrNum) || !strings.Contains(msg, tc.wantMessage) {
				t.Fatalf("error = %q, want ArangoDB error %s mentioning %q", msg, tc.wantErrNum, tc.wantMessage)
			}
		})
	}

	t.Run("query statistics", func(t *testing.T) {
		requestBody := fmt.Sprintf(`{"query": "FOR doc IN %s FILTER doc.status == 'active' RETURN doc.name"}`, integrationTestCollection)
		resp, err := http.Post("http://127.0.0.1:5000/api/tool/my-execute-aql/invoke", "application/json", bytes.NewBufferString(requestBody))
		if err != nil {
			t.Fatalf("error when sending a request: %s", err)
		}
		defer resp.Body.Close()
		var body map[string]any
		if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
			t.Fatalf("error parsing response body: %v", err)
		}
		var result struct {
			Count int `json:"count"`
			Stats struct {
				ScannedFull int `json:"scannedFull"`
				Filtered    int `json:"filtered"`
			} `json:"stats"`
		}
		if err := json.Unmarshal([]byte(body["result"].(string)), &result); err != nil {
			t.Fatalf("unable to decode result %v: %v", body, err)
		}
		if result.Count != 1 || result.Stats.ScannedFull != 2 || result.Stats.Filtered != 1 {
			t.Fatalf("unexpected count/stats: %+v", result)
		}
	})

	tracer := noop.NewTracerProvider().Tracer("test")
	port := sourceConfig["port"].(int)
	baseCfg := arangosrc.Config{
		Name:     "direct",
		Type:     ArangoDBSourceType,
		Host:     ArangoDBHost,
		Port:     port,
		Database: ArangoDBDatabase,
		User:     ArangoDBUser,
		Password: ArangoDBPass,
	}

	t.Run("jwt authentication", func(t *testing.T) {
		cfg := baseCfg
		cfg.AuthMethod = arangosrc.AuthMethodJWT
		src, err := cfg.Initialize(ctx, tracer)
		if err != nil {
			t.Fatalf("Initialize() with jwt error = %v", err)
		}
		result, err := src.(*arangosrc.Source).RunAQL(ctx, "FOR doc IN @@c FILTER doc.status == @s RETURN doc.name", map[string]any{"@c": integrationTestCollection, "s": "active"})
		if err != nil {
			t.Fatalf("RunAQL() with jwt error = %v", err)
		}
		if encoded, _ := json.Marshal(result.Results); string(encoded) != `["Alice"]` {
			t.Fatalf("results = %s, want [\"Alice\"]", encoded)
		}
	})

	// Connection problems surface when the source is initialized, before any
	// tool is served, and must never echo the password.
	initFailureTcs := []struct {
		name   string
		mutate func(*arangosrc.Config)
	}{
		{"wrong password (basic)", func(c *arangosrc.Config) { c.Password = "wrong-password-value" }},
		{"wrong password (jwt)", func(c *arangosrc.Config) {
			c.Password = "wrong-password-value"
			c.AuthMethod = arangosrc.AuthMethodJWT
		}},
		{"unknown database", func(c *arangosrc.Config) { c.Database = "no_such_database" }},
		{"unknown user", func(c *arangosrc.Config) { c.User = "no_such_user" }},
	}
	for _, tc := range initFailureTcs {
		t.Run(tc.name, func(t *testing.T) {
			cfg := baseCfg
			tc.mutate(&cfg)
			_, err := cfg.Initialize(ctx, tracer)
			if err == nil {
				t.Fatal("Initialize() succeeded, want an error")
			}
			if strings.Contains(err.Error(), cfg.Password) {
				t.Fatalf("Initialize() error exposes the password: %v", err)
			}
		})
	}
}
