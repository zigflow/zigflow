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

package schema

import (
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	upstream "github.com/zigflow/schema"
	"github.com/zigflow/zigflow/pkg/utils"
)

const (
	typeObject = "object"
	typeString = "string"
)

func BuildSchema(version, format string) (*jsonschema.Schema, error) {
	s, err := upstream.BuildSchema(version, format)
	if err != nil {
		return nil, err
	}

	// Upstream shares definition pointers, so copy the definition and slice before extending them.
	call := *s.Defs["callTask"]
	variants := make([]*jsonschema.Schema, len(call.OneOf), len(call.OneOf)+1)
	copy(variants, call.OneOf)
	variants = append(variants, openAPICall())
	call.OneOf = variants
	s.Defs["callTask"] = &call

	if _, err := s.Resolve(nil); err != nil {
		return nil, fmt.Errorf("error resolving schema: %w", err)
	}
	return s, nil
}

func ValidateDocument(doc map[string]any) error {
	s, err := BuildSchema("development", "json")
	if err != nil {
		return fmt.Errorf("building schema: %w", err)
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		return fmt.Errorf("resolving schema: %w", err)
	}
	return resolved.Validate(doc)
}

func openAPICall() *jsonschema.Schema {
	return &jsonschema.Schema{
		Type:                  typeObject,
		Title:                 "CallOpenAPI",
		Description:           "Defines the OpenAPI operation to call.",
		Required:              []string{"call", "with"},
		UnevaluatedProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
		AllOf: []*jsonschema.Schema{
			{Ref: "#/$defs/taskBase"},
			{
				Properties: map[string]*jsonschema.Schema{
					"call": {Type: typeString, Const: utils.Ptr[any]("openapi")},
					"with": {
						Type:                 typeObject,
						Title:                "OpenAPIArguments",
						Description:          "The OpenAPI call arguments.",
						Required:             []string{"document", "operationId"},
						AdditionalProperties: &jsonschema.Schema{Not: &jsonschema.Schema{}},
						Properties: map[string]*jsonschema.Schema{
							"document": {Ref: "#/$defs/externalResource"},
							"operationId": {
								Type:      typeString,
								MinLength: utils.Ptr(1),
							},
							"parameters": {
								Type:                 typeObject,
								AdditionalProperties: &jsonschema.Schema{},
							},
							"output": {
								Type: typeString,
								Enum: []any{"raw", "content", "response"},
							},
							"redirect": {Type: "boolean"},
							// Authentication is validated structurally here; execution rejects it.
							"authentication": {Type: typeObject},
						},
					},
				},
			},
		},
	}
}
