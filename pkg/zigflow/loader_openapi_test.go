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

package zigflow_test

import (
	"strings"
	"testing"

	"github.com/open-workflow-specification/sdk-go/v4/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zigflow/zigflow/pkg/zigflow"
)

const openAPIWorkflow = `document:
  dsl: 1.0.0
  taskQueue: test
  workflowType: openapi-test
  version: 1.0.0
do:
  - getPet:
      call: openapi
      with:
        document:
          endpoint: https://example.invalid/openapi.yaml
        operationId: getPet
        parameters:
          petId: 42
        output: content
        redirect: false
`

func TestValidateBytesOpenAPI(t *testing.T) {
	// Validation must not fetch the OpenAPI document. The endpoint is unreachable.
	require.NoError(t, zigflow.ValidateBytes([]byte(openAPIWorkflow)))
	wf, err := zigflow.LoadFromBytes([]byte(openAPIWorkflow))
	require.NoError(t, err)
	require.NotNil(t, wf.Do)
	require.Len(t, *wf.Do, 1)
	call, ok := (*wf.Do)[0].Task.(*model.CallOpenAPI)
	require.True(t, ok)
	assert.Equal(t, "getPet", call.With.OperationID)
	assert.Equal(t, "content", call.With.Output)
}

func TestValidateBytesOpenAPIRejectsInvalidFields(t *testing.T) {
	for _, tt := range []struct {
		name string
		from string
		to   string
	}{
		{"missing document", "        document:\n          endpoint: https://example.invalid/openapi.yaml\n", ""},
		{"missing operation", "        operationId: getPet\n", ""},
		{"empty operation", "operationId: getPet", `operationId: ""`},
		{"unknown argument", "operationId: getPet", "operationId: getPet\n        unknown: true"},
		{"unknown task field", "call: openapi", "call: openapi\n      unknown: true"},
		{"invalid output", "output: content", "output: json"},
		{"invalid redirect", "redirect: false", `redirect: "false"`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			content := strings.Replace(openAPIWorkflow, tt.from, tt.to, 1)
			require.ErrorIs(t, zigflow.ValidateBytes([]byte(content)), zigflow.ErrSchemaValidation)
		})
	}
}
