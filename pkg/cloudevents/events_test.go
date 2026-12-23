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

package cloudevents

import (
	"context"
	"os"
	"testing"

	sdk "github.com/cloudevents/sdk-go/v2"
	"github.com/open-workflow-specification/sdk-go/v4/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmitBuildsEventOnlyForEnabledClients(t *testing.T) {
	dir := t.TempDir()
	file := &ClientConfig{Name: "file", Protocol: "file", Target: dir}
	require.NoError(t, file.load())

	tests := []struct {
		name    string
		clients []*ClientConfig
		want    int
	}{
		{name: "no clients", want: 0},
		{name: "only disabled clients", clients: []*ClientConfig{{Name: "off", Disabled: true}}, want: 0},
		{name: "an enabled client", clients: []*ClientConfig{{Name: "off", Disabled: true}, file}, want: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			e := &Events{
				Clients:  tc.clients,
				workflow: &model.Workflow{Document: model.Document{Namespace: "ns", Name: "wf"}},
			}

			built := 0
			e.Emit(context.Background(), "task.started", func(*sdk.Event) { built++ })
			assert.Equal(t, tc.want, built)
		})
	}

	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, files, 1, "the enabled client writes the event")
}
