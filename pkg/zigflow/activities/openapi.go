/*
 * Copyright 2025 - 2026 Zigflow authors <https://github.com/zigflow/zigflow/graphs/contributors>
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package activities

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/open-workflow-specification/sdk-go/v4/model"
	"github.com/zigflow/zigflow/pkg/utils"
	"go.temporal.io/sdk/temporal"
	"sigs.k8s.io/yaml"
)

func init() {
	Registry = append(Registry, &CallOpenAPI{})
}

type CallOpenAPI struct{}

const openAPIParameterBody = "body"

func ValidateOpenAPIArguments(args model.OpenAPIArguments) error {
	if args.Document == nil || args.Document.Endpoint == nil {
		return fmt.Errorf("OpenAPI document.endpoint is required")
	}
	endpoint := args.Document.Endpoint
	if config := endpoint.EndpointConfig; config != nil {
		if config.Authentication != nil {
			return fmt.Errorf("OpenAPI document authentication is not supported")
		}
		endpoint = &model.Endpoint{RuntimeExpression: config.RuntimeExpression, URITemplate: config.URI}
	}
	if endpoint.String() == "" {
		return fmt.Errorf("OpenAPI document.endpoint is required")
	}
	if !model.IsStrictExpr(endpoint.String()) {
		if _, err := openAPIURL(endpoint.String()); err != nil {
			return fmt.Errorf("OpenAPI document.endpoint: %w", err)
		}
	}
	if strings.TrimSpace(args.OperationID) == "" {
		return fmt.Errorf("OpenAPI operationId is required")
	}
	if args.Authentication != nil {
		return fmt.Errorf("OpenAPI authentication is not supported")
	}
	if !slices.Contains([]string{"", httpOutputContent, "response", httpOutputRaw}, args.Output) {
		return fmt.Errorf("OpenAPI output must be content, response or raw")
	}
	return nil
}

func openAPIArgumentsTree(args model.OpenAPIArguments) (map[string]any, error) {
	data, err := json.Marshal(args)
	if err != nil {
		return nil, err
	}
	var tree map[string]any
	err = json.Unmarshal(data, &tree)
	return tree, err
}

func openAPIArgumentsFromTree(tree any) (model.OpenAPIArguments, error) {
	var args model.OpenAPIArguments
	data, err := json.Marshal(tree)
	if err != nil {
		return args, err
	}
	err = json.Unmarshal(data, &args)
	return args, err
}

func ResolveOpenAPIInputs(task *model.CallOpenAPI, state *utils.State) (*model.CallOpenAPI, *utils.ActivityInputs, error) {
	tree, err := openAPIArgumentsTree(task.With)
	if err != nil {
		return nil, nil, err
	}
	resolved, inputs, err := utils.ResolveActivityInputs(tree, state, true)
	if err != nil {
		return nil, nil, err
	}
	resolvedTask := *task
	resolvedTask.With, err = openAPIArgumentsFromTree(resolved)
	return &resolvedTask, inputs, err
}

func (c *CallOpenAPI) CallOpenAPIActivity(
	ctx context.Context, task *model.CallOpenAPI, input any, state *utils.State,
) (any, error) {
	state = state.Clone().AddActivityInfo(ctx)
	tree, err := openAPIArgumentsTree(task.With)
	if err != nil {
		return nil, openAPIError(err)
	}
	resolved, err := utils.EvaluateActivityInput("", tree, state)
	if err != nil {
		return nil, openAPIError(err)
	}
	args, err := openAPIArgumentsFromTree(resolved)
	if err != nil {
		return nil, openAPIError(err)
	}
	if err := ValidateOpenAPIArguments(args); err != nil {
		return nil, openAPIError(err)
	}

	// Neither resolved values nor strings supplied by the API document are expressions.
	state.ActivityInputs = &utils.ActivityInputs{}
	httpTask := &model.CallHTTP{TaskBase: task.TaskBase, Call: "http", With: model.HTTPArguments{
		Method: http.MethodGet, Endpoint: args.Document.Endpoint, Output: httpOutputRaw,
	}}
	client := &CallHTTP{}
	result, err := client.CallHTTPActivity(ctx, httpTask, input, state)
	if err != nil {
		return nil, err
	}
	data, err := base64.StdEncoding.DecodeString(result.(string))
	if err != nil {
		return nil, openAPIError(err)
	}
	httpTask.With, err = openAPIRequest(data, args)
	if err != nil {
		return nil, openAPIError(err)
	}
	return client.CallHTTPActivity(ctx, httpTask, input, state)
}

func openAPIError(err error) error {
	return temporal.NewNonRetryableApplicationError("invalid OpenAPI call", "CallOpenAPI error", err)
}

type openAPIDocument struct {
	OpenAPI  string                                `json:"openapi"`
	Swagger  string                                `json:"swagger"`
	Host     string                                `json:"host"`
	BasePath string                                `json:"basePath"`
	Schemes  []string                              `json:"schemes"`
	Consumes []string                              `json:"consumes"`
	Servers  []openAPIServer                       `json:"servers"`
	Paths    map[string]map[string]json.RawMessage `json:"paths"`
}

type openAPIServer struct {
	URL string `json:"url"`
}

type openAPIOperation struct {
	OperationID string             `json:"operationId"`
	Parameters  []openAPIParameter `json:"parameters"`
	Servers     []openAPIServer    `json:"servers"`
	Schemes     []string           `json:"schemes"`
	Consumes    []string           `json:"consumes"`
	RequestBody *struct {
		Ref      string                     `json:"$ref"`
		Required bool                       `json:"required"`
		Content  map[string]json.RawMessage `json:"content"`
	} `json:"requestBody"`
}

type openAPIParameter struct {
	Ref           string          `json:"$ref"`
	Name          string          `json:"name"`
	In            string          `json:"in"`
	Required      bool            `json:"required"`
	Style         string          `json:"style"`
	AllowReserved bool            `json:"allowReserved"`
	Content       json.RawMessage `json:"content"`
}

func openAPIRequest(data []byte, args model.OpenAPIArguments) (model.HTTPArguments, error) {
	var doc openAPIDocument
	var request model.HTTPArguments
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return request, fmt.Errorf("invalid OpenAPI document: %w", err)
	}
	if doc.Swagger != "2.0" && !strings.HasPrefix(doc.OpenAPI, "3.0.") && !strings.HasPrefix(doc.OpenAPI, "3.1.") {
		return request, fmt.Errorf("unsupported OpenAPI version: expected Swagger 2.0 or OpenAPI 3.0/3.1")
	}
	path, method, op, err := doc.operation(args.OperationID)
	if err != nil {
		return request, err
	}
	base, err := doc.server(args.Document.Endpoint.String(), op)
	if err != nil {
		return request, err
	}
	request = model.HTTPArguments{Method: method, Output: args.Output, Redirect: args.Redirect}
	headers, query := map[string]any{}, map[string]any{}
	if err := op.requestBody(); err != nil {
		return request, err
	}
	if len(op.Consumes) == 0 {
		op.Consumes = doc.Consumes
	}
	path, err = op.parameters(path, args.Parameters, &request, headers, query)
	if err != nil {
		return request, err
	}
	endpoint := strings.TrimRight(base.String(), "/") + path
	if len(query) > 0 {
		values := url.Values{}
		for name, value := range query {
			values.Set(name, fmt.Sprint(value))
		}
		endpoint += "?" + values.Encode()
	}
	request.Endpoint = model.NewEndpoint(endpoint)
	request.Headers = model.NewObjectOrRuntimeExpr(headers)
	return request, nil
}

func (d *openAPIDocument) operation(id string) (
	selectedPath, selectedMethod string, selected *openAPIOperation, err error,
) {
	for _, path := range slices.Sorted(maps.Keys(d.Paths)) {
		item := d.Paths[path]
		if _, ok := item["$ref"]; ok {
			return "", "", nil, fmt.Errorf("OpenAPI path references are not supported")
		}
		for _, method := range []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"} {
			data, ok := item[method]
			if !ok {
				continue
			}
			var op openAPIOperation
			if err := json.Unmarshal(data, &op); err != nil {
				return "", "", nil, err
			}
			if op.OperationID != id {
				continue
			}
			if selected != nil {
				return "", "", nil, fmt.Errorf("duplicate operationId %q", id)
			}
			if err := op.inherit(item); err != nil {
				return "", "", nil, err
			}
			selectedPath, selectedMethod, selected = path, strings.ToUpper(method), &op
		}
	}
	if selected == nil {
		return "", "", nil, fmt.Errorf("operationId %q not found in OpenAPI document", id)
	}
	return selectedPath, selectedMethod, selected, nil
}

func (o *openAPIOperation) inherit(item map[string]json.RawMessage) error {
	var inherited []openAPIParameter
	if data, ok := item["parameters"]; ok {
		if err := json.Unmarshal(data, &inherited); err != nil {
			return err
		}
	}
	for _, p := range inherited {
		if !slices.ContainsFunc(o.Parameters, func(v openAPIParameter) bool { return v.Name == p.Name && v.In == p.In }) {
			o.Parameters = append(o.Parameters, p)
		}
	}
	if len(o.Servers) == 0 {
		if data, ok := item["servers"]; ok {
			return json.Unmarshal(data, &o.Servers)
		}
	}
	return nil
}

func openAPIURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("URL must use HTTP or HTTPS with a host")
	}
	return u, nil
}

func (d *openAPIDocument) server(documentURL string, op *openAPIOperation) (*url.URL, error) {
	base, err := openAPIURL(documentURL)
	if err != nil {
		return nil, err
	}
	// Document download credentials must not leak into relative API URLs.
	base.User, base.RawQuery, base.Fragment = nil, "", ""
	server := "/"
	if d.Swagger == "2.0" {
		if d.Host != "" {
			base.Host = d.Host
		}
		schemes := d.Schemes
		if len(op.Schemes) > 0 {
			schemes = op.Schemes
		}
		if len(schemes) > 0 {
			base.Scheme = schemes[0]
		}
		server = d.BasePath
		base.Path = ""
	} else {
		servers := d.Servers
		if len(op.Servers) > 0 {
			servers = op.Servers
		}
		if len(servers) > 0 {
			server = servers[0].URL
		}
	}
	if strings.ContainsAny(server, "{}") {
		return nil, fmt.Errorf("OpenAPI server variables are not supported")
	}
	reference, err := url.Parse(server)
	if err != nil {
		return nil, err
	}
	base = base.ResolveReference(reference)
	if base.RawQuery != "" || base.Fragment != "" {
		return nil, fmt.Errorf("OpenAPI server query and fragment are not supported")
	}
	return openAPIURL(base.String())
}

func (o *openAPIOperation) requestBody() error {
	if o.RequestBody == nil {
		return nil
	}
	if o.RequestBody.Ref != "" {
		return fmt.Errorf("OpenAPI requestBody references are not supported")
	}
	if _, ok := o.RequestBody.Content[jsonMediaType]; !ok {
		return fmt.Errorf("OpenAPI requestBody supports only application/json")
	}
	if slices.ContainsFunc(o.Parameters, func(p openAPIParameter) bool { return p.Name == openAPIParameterBody }) {
		return fmt.Errorf("OpenAPI requestBody conflicts with parameter named body")
	}
	o.Parameters = append(o.Parameters, openAPIParameter{
		Name: openAPIParameterBody, In: openAPIParameterBody, Required: o.RequestBody.Required,
	})
	o.Consumes = []string{jsonMediaType}
	return nil
}

func (o *openAPIOperation) parameters(
	path string, values map[string]any, request *model.HTTPArguments, headers, query map[string]any,
) (string, error) {
	used := map[string]bool{}
	for i := range o.Parameters {
		p := &o.Parameters[i]
		if p.Ref != "" {
			return "", fmt.Errorf("OpenAPI parameter references are not supported")
		}
		value, ok := values[p.Name]
		if !ok {
			if p.Required || p.In == "path" {
				return "", fmt.Errorf("required parameter %q is missing", p.Name)
			}
			continue
		}
		used[p.Name] = true
		if p.In == openAPIParameterBody {
			if err := o.encodeBody(value, request, headers); err != nil {
				return "", err
			}
			continue
		}
		var err error
		path, err = p.place(path, value, headers, query)
		if err != nil {
			return "", err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if !used[name] {
			return "", fmt.Errorf("unknown parameter %q", name)
		}
	}
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "{}?#") {
		return "", fmt.Errorf("invalid or unresolved OpenAPI path %q", path)
	}
	return path, nil
}

func (o *openAPIOperation) encodeBody(value any, request *model.HTTPArguments, headers map[string]any) error {
	if len(o.Consumes) > 0 && !slices.Contains(o.Consumes, jsonMediaType) {
		return fmt.Errorf("OpenAPI body supports only application/json")
	}
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	request.Body, headers["Content-Type"] = body, jsonMediaType
	return nil
}

func (p *openAPIParameter) place(path string, value any, headers, query map[string]any) (string, error) {
	style := "simple"
	if p.In == "query" || p.In == "cookie" {
		style = "form"
	}
	if (p.Style != "" && p.Style != style) || p.AllowReserved || len(p.Content) > 0 {
		return "", fmt.Errorf("unsupported serialisation for OpenAPI parameter %q", p.Name)
	}
	var text string
	switch v := value.(type) {
	case float64:
		text = strconv.FormatFloat(v, 'f', -1, 64)
	case string, bool, int, json.Number:
		text = fmt.Sprint(v)
	default:
		return "", fmt.Errorf("OpenAPI parameter %q must be a scalar", p.Name)
	}
	switch p.In {
	case "path":
		path = strings.ReplaceAll(path, "{"+p.Name+"}", url.PathEscape(text))
	case "query":
		query[p.Name] = text
	case "header":
		headers[http.CanonicalHeaderKey(p.Name)] = text
	case "cookie":
		// #nosec G124 -- Request Cookie headers do not use Set-Cookie security attributes.
		cookie := &http.Cookie{Name: p.Name, Value: text}
		if err := cookie.Valid(); err != nil {
			return "", fmt.Errorf("invalid OpenAPI cookie: %w", err)
		}
		if previous, ok := headers["Cookie"]; ok {
			text = fmt.Sprint(previous) + "; " + cookie.String()
		} else {
			text = cookie.String()
		}
		headers["Cookie"] = text
	default:
		return "", fmt.Errorf("OpenAPI parameter location %q is not supported", p.In)
	}
	return path, nil
}
