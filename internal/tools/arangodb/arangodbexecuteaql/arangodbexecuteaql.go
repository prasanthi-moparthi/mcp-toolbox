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

// Package arangodbexecuteaql provides a dynamic AQL execution tool.
package arangodbexecuteaql

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/arangodb/go-driver/v2/arangodb/shared"
	"github.com/goccy/go-yaml"
	"github.com/googleapis/mcp-toolbox/internal/sources"
	"github.com/googleapis/mcp-toolbox/internal/sources/arangodb"
	"github.com/googleapis/mcp-toolbox/internal/tools"
	"github.com/googleapis/mcp-toolbox/internal/util"
	"github.com/googleapis/mcp-toolbox/internal/util/parameters"
)

const resourceType = "arangodb-execute-aql"

func init() {
	if !tools.Register(resourceType, newConfig) {
		panic(fmt.Sprintf("tool type %q already registered", resourceType))
	}
}

func newConfig(ctx context.Context, name string, decoder *yaml.Decoder) (tools.ToolConfig, error) {
	actual := Config{ConfigBase: tools.ConfigBase{Name: name}}
	if err := decoder.DecodeContext(ctx, &actual); err != nil {
		return nil, err
	}
	return actual, nil
}

type compatibleSource interface {
	ArangoDBSource()
	RunAQL(context.Context, string, map[string]any) (*arangodb.QueryResult, error)
}

type Config struct {
	tools.ConfigBase `yaml:",inline"`
	Type             string `yaml:"type" validate:"required"`
	Source           string `yaml:"source" validate:"required"`
}

var _ tools.ToolConfig = Config{}

func (cfg Config) ToolConfigType() string { return resourceType }

func (cfg Config) Initialize(context.Context) (tools.Tool, error) {
	if cfg.Description == "" {
		return nil, fmt.Errorf("description is required for tool %q", cfg.Name)
	}
	params := parameters.Parameters{
		parameters.NewStringParameter("query", "A complete AQL query to execute."),
		parameters.NewMapParameter(
			"bindVars",
			"Optional AQL bind variables.",
			"",
			parameters.WithMapRequired(false),
		),
	}
	allParameters, paramManifest, err := parameters.ProcessParameters(nil, params)
	if err != nil {
		return nil, err
	}
	return Tool{BaseTool: tools.NewBaseTool(
		cfg,
		tools.GetAnnotationsOrDefault(cfg.Annotations, tools.NewDestructiveAnnotations),
		tools.Manifest{Description: cfg.Description, Parameters: paramManifest, AuthRequired: cfg.AuthRequired},
		allParameters,
	)}, nil
}

var _ tools.Tool = Tool{}

type Tool struct{ tools.BaseTool[Config] }

func (t Tool) Invoke(ctx context.Context, s sources.Source, params parameters.ParamValues, accessToken tools.AccessToken) (any, util.ToolboxError) {
	source, ok := s.(compatibleSource)
	if !ok {
		return nil, util.NewClientServerError("source used is not compatible with the tool", http.StatusInternalServerError, nil)
	}
	values := params.AsMap()
	query, ok := values["query"].(string)
	if !ok {
		return nil, util.NewAgentError("parameter 'query' must be a string", nil)
	}
	if strings.TrimSpace(query) == "" {
		return nil, util.NewAgentError("parameter 'query' must be a non-empty string", nil)
	}
	var bindVars map[string]any
	if raw := values["bindVars"]; raw != nil {
		bindVars, ok = raw.(map[string]any)
		if !ok {
			return nil, util.NewAgentError("parameter 'bindVars' must be an object", nil)
		}
	}
	result, err := source.RunAQL(ctx, query, bindVars)
	if err != nil {
		if ctx.Err() != nil {
			return nil, util.NewClientServerError("AQL query context cancelled", http.StatusRequestTimeout, ctx.Err())
		}
		return nil, classifyError(err)
	}
	return map[string]any{"results": result.Results, "count": len(result.Results), "stats": result.Stats}, nil
}

// classifyError maps ArangoDB errors to toolbox error categories. The Go
// driver's error text carries only ArangoDB's message (no "status 401"), so
// util.ProcessGeneralError cannot tell authentication failures from AQL
// mistakes; the HTTP code on the ArangoError can.
func classifyError(err error) util.ToolboxError {
	ok, arangoErr := shared.IsArangoError(err)
	if !ok {
		// Connection refused, DNS failures, resets and client timeouts after
		// initialization mean ArangoDB is unreachable, not that the query is
		// wrong. The driver wraps them, so look through the chain.
		var netErr net.Error
		if errors.As(err, &netErr) {
			return util.NewClientServerError("unable to reach ArangoDB", http.StatusBadGateway, err)
		}
		return util.ProcessGeneralError(err)
	}
	switch {
	case arangoErr.Code == http.StatusUnauthorized:
		return util.NewClientServerError("ArangoDB rejected the configured credentials", http.StatusUnauthorized, err)
	case arangoErr.Code == http.StatusForbidden:
		return util.NewClientServerError("the ArangoDB user is not permitted to run this query", http.StatusForbidden, err)
	case arangoErr.Code == http.StatusTooManyRequests:
		// Keep the retryable status rather than asking the agent to rewrite
		// a query that was fine.
		return util.NewClientServerError("ArangoDB is rate limiting requests", http.StatusTooManyRequests, err)
	case arangoErr.Code >= http.StatusInternalServerError:
		return util.NewClientServerError("ArangoDB server error", http.StatusBadGateway, err)
	default:
		// Parse errors, unknown collections, missing bind parameters, unique
		// constraint violations, etc.: the agent can fix these by changing the
		// query, so return ArangoDB's message and error number to it.
		return util.NewAgentError(fmt.Sprintf("AQL query failed (ArangoDB error %d)", arangoErr.ErrorNum), err)
	}
}

func (t Tool) GetSourceName() string {
	return t.Cfg.Source
}

func (t Tool) ToConfig() tools.ToolConfig { return t.Cfg }

func (t Tool) ValidateSource(source sources.Source) error {
	_, ok := source.(compatibleSource)
	if !ok {
		return fmt.Errorf("invalid source for %q tool: source %q is not a compatible type", t.Cfg.Type, t.Cfg.Source)
	}
	return nil
}
