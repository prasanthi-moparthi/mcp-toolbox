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

package arangodbexecuteaql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	adb "github.com/arangodb/go-driver/v2/arangodb"
	"github.com/arangodb/go-driver/v2/arangodb/shared"
	"github.com/arangodb/go-driver/v2/connection"
	"github.com/google/go-cmp/cmp"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/arangodb"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

type mockSource struct {
	query string
	bind  map[string]any
	rows  []any
	stats adb.CursorStats
	err   error
}

func (s *mockSource) SourceType() string             { return "arangodb" }
func (s *mockSource) ToConfig() sources.SourceConfig { return nil }
func (s *mockSource) IsReadOnly() bool               { return false }
func (s *mockSource) ArangoDBSource()                {}
func (s *mockSource) RunAQL(_ context.Context, query string, bind map[string]any) (*arangodb.QueryResult, error) {
	s.query, s.bind = query, bind
	if s.err != nil {
		return nil, s.err
	}
	return &arangodb.QueryResult{Results: s.rows, Stats: s.stats}, nil
}

func newTool(t *testing.T) Tool {
	t.Helper()
	tool, err := (Config{ConfigBase: tools.ConfigBase{Name: "execute", Description: "Execute AQL"}, Type: resourceType, Source: "db"}).Initialize(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return tool.(Tool)
}

func invoke(t *testing.T, tool Tool, source sources.Source, values parameters.ParamValues) (any, util.ToolboxError) {
	t.Helper()
	return tool.Invoke(context.Background(), source, values, tools.AccessToken(""))
}

func TestInvoke(t *testing.T) {
	tool := newTool(t)
	tests := []struct {
		name   string
		values parameters.ParamValues
		rows   []any
		want   map[string]any
		query  string
		bind   map[string]any
	}{
		{"objects", parameters.ParamValues{{Name: "query", Value: "FOR x IN docs RETURN x"}, {Name: "bindVars", Value: map[string]any{"status": "active"}}}, []any{map[string]any{"name": "toolbox"}, map[string]any{"name": "arangodb"}}, map[string]any{"results": []any{map[string]any{"name": "toolbox"}, map[string]any{"name": "arangodb"}}, "count": 2, "stats": adb.CursorStats{}}, "FOR x IN docs RETURN x", map[string]any{"status": "active"}},
		{"scalars", parameters.ParamValues{{Name: "query", Value: "RETURN 1"}, {Name: "bindVars", Value: nil}}, []any{1, "two", nil}, map[string]any{"results": []any{1, "two", nil}, "count": 3, "stats": adb.CursorStats{}}, "RETURN 1", nil},
		{"empty", parameters.ParamValues{{Name: "query", Value: "RETURN []"}, {Name: "bindVars", Value: nil}}, []any{}, map[string]any{"results": []any{}, "count": 0, "stats": adb.CursorStats{}}, "RETURN []", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			source := &mockSource{rows: tc.rows}
			got, err := invoke(t, tool, source, tc.values)
			diff := cmp.Diff(tc.want, got)
			if err != nil || diff != "" {
				t.Fatalf("Invoke() error=%v diff=%s", err, diff)
			}
			diff = cmp.Diff(tc.bind, source.bind)
			if source.query != tc.query || diff != "" {
				t.Fatalf("query/bind vars changed: query=%q diff=%s", source.query, diff)
			}
		})
	}
}

func TestInvokeValidationAndErrors(t *testing.T) {
	tool := newTool(t)
	valid := parameters.ParamValues{{Name: "query", Value: "RETURN 1"}, {Name: "bindVars", Value: nil}}
	for _, tc := range []struct {
		name    string
		source  sources.Source
		values  parameters.ParamValues
		wantCat string
	}{
		{"incompatible source", incompatibleSource{}, valid, "SERVER_ERROR"},
		{"missing query", &mockSource{}, parameters.ParamValues{{Name: "query", Value: nil}}, "AGENT_ERROR"},
		{"empty query", &mockSource{}, parameters.ParamValues{{Name: "query", Value: "  "}}, "AGENT_ERROR"},
		{"invalid bind vars", &mockSource{}, parameters.ParamValues{{Name: "query", Value: "RETURN 1"}, {Name: "bindVars", Value: "no"}}, "AGENT_ERROR"},
		{"non-arango error", &mockSource{err: errors.New("AQL parse error")}, valid, "AGENT_ERROR"},
		{"aql syntax error", &mockSource{err: arangoErr(400, 1501, "syntax error, unexpected identifier")}, valid, "AGENT_ERROR"},
		{"unknown collection", &mockSource{err: arangoErr(404, 1203, "collection or view not found: missing")}, valid, "AGENT_ERROR"},
		{"missing bind parameter", &mockSource{err: arangoErr(400, 1551, "no value specified for declared bind parameter 'status'")}, valid, "AGENT_ERROR"},
		{"unique constraint", &mockSource{err: arangoErr(409, 1210, "unique constraint violated")}, valid, "AGENT_ERROR"},
		{"unauthorized", &mockSource{err: arangoErr(401, 11, "not authorized to execute this request")}, valid, "SERVER_ERROR"},
		{"forbidden", &mockSource{err: arangoErr(403, 11, "forbidden")}, valid, "SERVER_ERROR"},
		{"server error", &mockSource{err: arangoErr(503, 503, "service unavailable")}, valid, "SERVER_ERROR"},
		{"rate limited", &mockSource{err: arangoErr(429, 21003, "too many requests")}, valid, "SERVER_ERROR"},
		{"connection refused", &mockSource{err: wrappedNetErr(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED})}, valid, "SERVER_ERROR"},
		{"dns failure", &mockSource{err: wrappedNetErr(&net.DNSError{Err: "no such host", Name: "arangodb.invalid", IsNotFound: true})}, valid, "SERVER_ERROR"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := invoke(t, tool, tc.source, tc.values)
			if err == nil || string(err.Category()) != tc.wantCat {
				t.Fatalf("Invoke() error=%v category=%v", err, err.Category())
			}
		})
	}
}

// arangoErr builds a driver error the way RunAQL returns it: wrapped.
func arangoErr(code, errorNum int, msg string) error {
	return fmt.Errorf("unable to execute AQL query: %w", shared.ArangoError{HasError: true, Code: code, ErrorNum: errorNum, ErrorMessage: msg})
}

// wrappedNetErr wraps a network error the way the driver and RunAQL do:
// net/http returns *url.Error, which RunAQL wraps again with %w.
func wrappedNetErr(err error) error {
	return fmt.Errorf("unable to execute AQL query: %w", &url.Error{Op: "Post", URL: "http://arangodb:8529/_db/db/_api/cursor", Err: err})
}

func TestStatusCodes(t *testing.T) {
	tool := newTool(t)
	valid := parameters.ParamValues{{Name: "query", Value: "RETURN 1"}, {Name: "bindVars", Value: nil}}
	for _, tc := range []struct {
		name     string
		err      error
		wantCode int
	}{
		{"unauthorized", arangoErr(401, 11, "not authorized"), http.StatusUnauthorized},
		{"forbidden", arangoErr(403, 11, "forbidden"), http.StatusForbidden},
		{"rate limited", arangoErr(429, 21003, "too many requests"), http.StatusTooManyRequests},
		{"arangodb server error", arangoErr(503, 503, "service unavailable"), http.StatusBadGateway},
		{"connection refused", wrappedNetErr(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}), http.StatusBadGateway},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := invoke(t, tool, &mockSource{err: tc.err}, valid)
			var serverErr *util.ClientServerError
			if !errors.As(err, &serverErr) || serverErr.Code != tc.wantCode {
				t.Fatalf("got %#v, want a server error with code %d", err, tc.wantCode)
			}
		})
	}
}

// TestUnreachableDatabase runs the real driver against a server that has gone
// away, so the test does not depend on assumptions about how it wraps errors.
func TestUnreachableDatabase(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	endpoint := srv.URL
	srv.Close() // nothing listens on this address any more
	conn := connection.NewHttpConnection(connection.HttpConfiguration{
		Endpoint: connection.NewRoundRobinEndpoints([]string{endpoint}),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := adb.NewClient(conn).GetDatabase(ctx, "db", &adb.GetDatabaseOptions{SkipExistCheck: true})
	if err != nil {
		t.Fatal(err)
	}
	source := &arangodb.Source{Database: db}
	_, toolErr := newTool(t).Invoke(ctx, source, parameters.ParamValues{{Name: "query", Value: "RETURN 1"}, {Name: "bindVars", Value: nil}}, tools.AccessToken(""))
	var serverErr *util.ClientServerError
	if !errors.As(toolErr, &serverErr) || serverErr.Code != http.StatusBadGateway {
		t.Fatalf("unreachable database must be a 502 server error, got %#v", toolErr)
	}
}

func TestErrorDetails(t *testing.T) {
	tool := newTool(t)
	valid := parameters.ParamValues{{Name: "query", Value: "RETURN x"}, {Name: "bindVars", Value: nil}}
	_, err := invoke(t, tool, &mockSource{err: arangoErr(400, 1501, "syntax error, unexpected identifier")}, valid)
	if err == nil || !strings.Contains(err.Error(), "1501") || !strings.Contains(err.Error(), "syntax error, unexpected identifier") {
		t.Fatalf("agent error must carry ArangoDB's message and error number, got %v", err)
	}
	_, err = invoke(t, tool, &mockSource{err: arangoErr(401, 11, "not authorized")}, valid)
	var serverErr *util.ClientServerError
	if !errors.As(err, &serverErr) || serverErr.Code != http.StatusUnauthorized {
		t.Fatalf("401 must map to an unauthorized server error, got %#v", err)
	}
}

func TestInvokeReturnsStats(t *testing.T) {
	tool := newTool(t)
	stats := adb.CursorStats{ScannedFullInt: 10, FilteredInt: 7, ExecutionTimeInt: 0.25}
	got, err := invoke(t, tool, &mockSource{rows: []any{1}, stats: stats}, parameters.ParamValues{{Name: "query", Value: "RETURN 1"}, {Name: "bindVars", Value: nil}})
	if err != nil {
		t.Fatal(err)
	}
	encoded, jsonErr := json.Marshal(got)
	if jsonErr != nil {
		t.Fatal(jsonErr)
	}
	if want := `{"count":1,"results":[1],"stats":{"scannedFull":10,"filtered":7,"executionTime":0.25}}`; string(encoded) != want {
		t.Fatalf("response = %s, want %s", encoded, want)
	}
}

type incompatibleSource struct{}

func (incompatibleSource) SourceType() string             { return "other" }
func (incompatibleSource) ToConfig() sources.SourceConfig { return nil }
func (incompatibleSource) IsReadOnly() bool               { return false }

func TestRegistrationAndManifest(t *testing.T) {
	tool := newTool(t)
	manifest := tool.StaticManifest()
	if len(manifest.Parameters) != 2 || manifest.Parameters[0].Name != "query" || manifest.Parameters[1].Type != "object" || manifest.Parameters[1].Required {
		t.Fatalf("unexpected manifest: %#v", manifest.Parameters)
	}
	annotations := tool.GetAnnotations(nil)
	if annotations.ReadOnlyHint == nil || *annotations.ReadOnlyHint || annotations.IdempotentHint != nil {
		t.Fatal("arbitrary AQL must not be marked read-only or idempotent")
	}
}
