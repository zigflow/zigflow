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
	"encoding/json"
	"fmt"
	"strings"

	gh "github.com/mrsimonemms/golang-helpers"
	"github.com/rs/zerolog"
	"github.com/spf13/cobra"
	upstream "github.com/zigflow/schema"
	"sigs.k8s.io/yaml"
)

func NewSchemaCmd(version string) *cobra.Command {
	cmd := upstream.NewSchemaCmd(version)
	cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		format, err := cmd.Flags().GetString("output")
		if err != nil {
			return err
		}
		if format != "json" && format != "yaml" {
			return gh.FatalError{
				Msg: "Invalid output",
				WithParams: func(l *zerolog.Event) *zerolog.Event {
					return l.Str("output", format)
				},
			}
		}

		s, err := BuildSchema(version, format)
		if err != nil {
			return gh.FatalError{Cause: err, Msg: "Error building Zigflow schema"}
		}
		var data []byte
		if format == "yaml" {
			data, err = yaml.Marshal(s)
		} else {
			data, err = json.MarshalIndent(s, "", "  ")
		}
		if err != nil {
			return gh.FatalError{Cause: err, Msg: "Error building the schema in the desired output"}
		}
		_, err = fmt.Fprintln(cmd.OutOrStdout(), strings.TrimSpace(string(data)))
		return err
	}
	return cmd
}
