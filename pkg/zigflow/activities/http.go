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
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	neturl "net/url"
	"strconv"
	"strings"
	"time"

	"github.com/open-workflow-specification/sdk-go/v4/model"
	"github.com/zigflow/zigflow/pkg/utils"
	"github.com/zigflow/zigflow/pkg/zigflow/metadata"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
)

func init() {
	Registry = append(Registry, &CallHTTP{})
}

type httpRetryability int

const (
	httpSuccess httpRetryability = iota
	httpRetryable
	httpNonRetryable
)

const (
	httpOutputContent = "content"
	httpOutputRaw     = "raw"
)

// @link: https://github.com/open-workflow-specification/specification/blob/main/dsl-reference.md#http-response
type HTTPResponse struct {
	Request    HTTPRequest       `json:"request"`
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers,omitempty"`
	Content    any               `json:"content,omitempty"`
}

// @link: https://github.com/open-workflow-specification/specification/blob/main/dsl-reference.md#http-request
type HTTPRequest struct {
	Method  string            `json:"method"`
	URI     string            `json:"uri"`
	Headers map[string]string `json:"headers,omitempty"`
}

var retryableHTTPStatusCodes = map[int]struct{}{
	408: {}, // Server timeout
	429: {}, // Rate-limited
}

var nonRetryableHTTPStatusCodes = map[int]struct{}{
	501: {}, // Not implemented - no point retrying
}

type CallHTTP struct{}

func (c *CallHTTP) CallHTTPActivity(ctx context.Context, task *model.CallHTTP, input any, state *utils.State) (any, error) {
	logger := activity.GetLogger(ctx)
	logger.Debug("Running call HTTP activity")

	stopHeartbeat := metadata.StartActivityHeartbeat(ctx, task.GetBase())
	defer stopHeartbeat()

	state = state.Clone().AddActivityInfo(ctx)

	info := activity.GetInfo(ctx)

	resp, method, url, reqHeaders, err := c.callHTTPAction(ctx, task, info.StartToCloseTimeout, state)
	if err != nil {
		logger.Error("Error making HTTP call", "method", method, "url", url, "error", err)
		return nil, err
	}
	defer func() {
		err = resp.Body.Close()
		if err != nil {
			logger.Error("Error closing body reader", "error", err)
		}
	}()

	bodyRes, err := io.ReadAll(resp.Body)
	if err != nil {
		logger.Error("Error reading HTTP body", "method", method, "url", url, "error", err)
		return nil, err
	}

	// Try converting the body as JSON, returning as string if not possible
	var content any
	if err := json.Unmarshal(bodyRes, &content); err != nil {
		logger.Debug("Error converting body to JSON", "error", err)
		content = string(bodyRes)
	}

	status := c.classifyHTTPStatus(resp.StatusCode)
	if task.With.Redirect && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		status = httpSuccess
	}
	switch status {
	case httpRetryable:
		logger.Debug("CallHTTP returned retryable error", "statusCode", resp.StatusCode, "responseBody", content)
		return nil, temporal.NewApplicationErrorWithOptions(
			"CallHTTP returned retryable error",
			"CallHTTP retryable error",
			temporal.ApplicationErrorOptions{
				NonRetryable:   false,
				Cause:          errors.New(resp.Status),
				NextRetryDelay: c.parseRetryAfter(resp.Header.Get("Retry-After")),
				Details: []any{
					map[string]any{
						"statusCode":      resp.StatusCode,
						httpOutputContent: content,
					},
				},
			},
		)
	case httpNonRetryable:
		logger.Error("CallHTTP returned non-retryable error", "statusCode", resp.StatusCode, "responseBody", content)
		return nil, temporal.NewNonRetryableApplicationError(
			"CallHTTP returned non-retryable error",
			"CallHTTP non-retryable error",
			errors.New(resp.Status),
			map[string]any{
				"statusCode":      resp.StatusCode,
				httpOutputContent: content,
			},
		)
	}

	respHeader := map[string]string{}
	for k, v := range resp.Header {
		respHeader[k] = strings.Join(v, ", ")
	}

	httpResponse := HTTPResponse{
		Request: HTTPRequest{
			Method:  method,
			URI:     url,
			Headers: reqHeaders,
		},
		StatusCode: resp.StatusCode,
		Headers:    respHeader,
		Content:    content,
	}

	return ParseOutput(task.With.Output, httpResponse, bodyRes), err
}

func (c *CallHTTP) callHTTPAction(ctx context.Context, task *model.CallHTTP, timeout time.Duration, state *utils.State) (
	resp *http.Response,
	method, url string,
	reqHeaders map[string]string,
	err error,
) {
	logger := activity.GetLogger(ctx)

	args, err := ParseHTTPArguments(task, state)
	if err != nil {
		return resp,
			method, url,
			reqHeaders,
			err
	}

	method = strings.ToUpper(args.Method)
	url = args.Endpoint.String()

	// Resolved before the body: the encoding depends on Content-Type
	headers, err := objectOrRuntimeExprToMap("headers", args.Headers)
	if err != nil {
		return resp, method, url, reqHeaders, err
	}
	reqHeaders = map[string]string{}
	for k, v := range headers {
		reqHeaders[k] = fmt.Sprint(v)
	}

	body := encodeHTTPBody(args.Body, headerValue(reqHeaders, "Content-Type"))

	logger.Debug("Making HTTP call", "method", method, "url", url)
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewBuffer(body))
	if err != nil {
		logger.Error("Error making HTTP request", "method", method, "url", url, "error", err)
		return resp, method, url, reqHeaders, err
	}

	for k, v := range reqHeaders {
		req.Header.Add(k, v)
	}

	// Add in query strings
	query, err := objectOrRuntimeExprToMap("query", args.Query)
	if err != nil {
		return resp, method, url, reqHeaders, err
	}
	q := req.URL.Query()
	for k, v := range query {
		q.Add(k, fmt.Sprint(v))
	}
	req.URL.RawQuery = q.Encode()

	client := &http.Client{
		Timeout: timeout,
	}

	if !args.Redirect {
		client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		}
	}

	// #nosec G704 -- URL is operator-defined in workflow YAML; SSRF is a deployment concern, not a code defect
	resp, err = client.Do(req)
	if err != nil {
		return resp, method, url, reqHeaders, err
	}

	return resp, method, url, reqHeaders, err
}

func (c *CallHTTP) classifyHTTPStatus(code int) httpRetryability {
	if _, ok := retryableHTTPStatusCodes[code]; ok {
		return httpRetryable
	}

	if _, ok := nonRetryableHTTPStatusCodes[code]; ok {
		return httpNonRetryable
	}

	switch {
	case code >= 300 && code < 500:
		return httpNonRetryable
	case code >= 500 && code < 600:
		return httpRetryable
	default:
		return httpSuccess
	}
}

// objectOrRuntimeExprToMap extracts the string-keyed object held by an
// *model.ObjectOrRuntimeExpr. By the time HTTPArguments are parsed, any runtime
// expressions have already been evaluated by ParseHTTPArguments, so the value
// is expected to be a concrete object. It returns a nil map when the field is
// unset, and an error when the value evaluates to a non-object so that callers
// fail fast rather than silently dropping invalid headers or query values.
func objectOrRuntimeExprToMap(name string, o *model.ObjectOrRuntimeExpr) (map[string]any, error) {
	if o == nil || o.AsStringOrMap() == nil {
		return nil, nil
	}
	m, ok := o.AsStringOrMap().(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must evaluate to an object, got %T", name, o.AsStringOrMap())
	}
	return m, nil
}

// ParseHTTPArguments evaluates the task's `with` inside the activity: every
// expression for a task scheduled with unresolved inputs, otherwise only those
// the workflow deferred (see utils.ActivityInputs).
func ParseHTTPArguments(task *model.CallHTTP, state *utils.State) (*model.HTTPArguments, error) {
	data, err := httpArgumentsTree(task)
	if err != nil {
		return nil, err
	}

	obj, err := utils.EvaluateActivityInput("", data, state)
	if err != nil {
		return nil, fmt.Errorf("error traversing http data object: %w", err)
	}

	return httpArgumentsFromTree(obj)
}

// ResolveHTTPInputs returns a copy of task with its `with` resolved in the
// workflow, leaving expressions that read $data.activity for the activity.
func ResolveHTTPInputs(task *model.CallHTTP, state *utils.State) (*model.CallHTTP, *utils.ActivityInputs, error) {
	data, err := httpArgumentsTree(task)
	if err != nil {
		return nil, nil, err
	}

	obj, inputs, err := utils.ResolveActivityInputs(data, state, true)
	if err != nil {
		return nil, nil, fmt.Errorf("error traversing http data object: %w", err)
	}

	args, err := httpArgumentsFromTree(obj)
	if err != nil {
		return nil, nil, err
	}

	resolved := *task
	resolved.With = *args
	return &resolved, inputs, nil
}

// httpArgumentsTree converts `with` to the map both the workflow and the
// activity evaluate. Note that I looked at the github.com/go-viper/mapstructure/v2.Decode
// function, but this wasn't able to decode some of the more complex data types. This is
// more heavyweight than I'd like, but it's fine for now.
func httpArgumentsTree(task *model.CallHTTP) (map[string]any, error) {
	// First, we need to convert it to map[string]any
	b, err := json.Marshal(task.With)
	if err != nil {
		return nil, fmt.Errorf("error marshalling object to bytes: %w", err)
	}

	// Next, convert it to a map so we can traverse
	var data map[string]any
	if err := json.Unmarshal(b, &data); err != nil {
		return nil, fmt.Errorf("error unmarshalling data to map: %w", err)
	}

	return data, nil
}

func httpArgumentsFromTree(obj any) (*model.HTTPArguments, error) {
	// Now, put it back to a JSON string
	e, err := json.Marshal(obj)
	if err != nil {
		return nil, fmt.Errorf("error marshalling object to bytes: %w", err)
	}

	// Finally, convert back to HTTPArguments
	var result model.HTTPArguments
	if err := json.Unmarshal(e, &result); err != nil {
		return nil, fmt.Errorf("error unmarshalling data to map: %w", err)
	}

	return &result, nil
}

// Calculate the delay in seconds. If 0 returned, use the default Temporal RetryPolicy
func (c *CallHTTP) parseRetryAfter(value string) time.Duration {
	// Check a value set
	value = strings.TrimSpace(value)
	if value != "" {
		const maxRetryAfterSeconds = math.MaxInt64 / int64(time.Second)

		seconds, err := strconv.ParseInt(value, 10, 64)
		if err == nil {
			if seconds <= 0 || seconds > maxRetryAfterSeconds {
				return 0
			}

			return time.Duration(seconds) * time.Second
		}

		if retryAt, err := http.ParseTime(value); err == nil {
			delay := time.Until(retryAt)

			if delay > 0 {
				return delay
			}
		}
	}

	return 0
}

func ParseOutput(outputType string, httpResp HTTPResponse, raw []byte) any {
	var output any
	switch outputType {
	case httpOutputRaw:
		// Base64 encoded HTTP response content - use the bodyRes
		output = base64.StdEncoding.EncodeToString(raw)
	case "response":
		// HTTP response
		output = httpResp
	default:
		// Content
		output = httpResp.Content
	}

	return output
}

const (
	formMediaType = "application/x-www-form-urlencoded"
	jsonMediaType = "application/json"
)

// headerValue looks up a header case-insensitively, as HTTP header names are
// not case-sensitive but Go maps are.
func headerValue(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func isJSONMediaType(mediaType string) bool {
	return mediaType == jsonMediaType || strings.HasSuffix(mediaType, "+json")
}

// encodeHTTPBody encodes the request body for the declared Content-Type.
// Bodies are held as JSON, so form endpoints need re-encoding; every other
// media type is returned unchanged.
func encodeHTTPBody(body json.RawMessage, contentType string) []byte {
	if len(body) == 0 {
		return body
	}

	mediaType := strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))

	// UseNumber keeps numeric literals exact
	var v any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return body // not JSON: already raw bytes
	}

	// A string under a non-JSON media type is already encoded: send it verbatim
	// rather than JSON-quoted
	if s, ok := v.(string); ok && mediaType != "" && !isJSONMediaType(mediaType) {
		return []byte(s)
	}

	if mediaType == formMediaType {
		obj, ok := v.(map[string]any)
		if !ok {
			return body
		}
		return []byte(formEncode(obj))
	}

	return body
}

// formEncode renders an object as application/x-www-form-urlencoded.
// Values.Encode sorts keys, so the output is deterministic.
func formEncode(obj map[string]any) string {
	values := neturl.Values{}
	for k, v := range obj {
		if items, ok := v.([]any); ok {
			for _, item := range items {
				values.Add(k, formValue(item))
			}
			continue
		}
		values.Set(k, formValue(v))
	}
	return values.Encode()
}

func formValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case bool:
		return strconv.FormatBool(t)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}
