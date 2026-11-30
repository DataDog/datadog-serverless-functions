// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package batcher

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBatch(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		maxItemSize      int
		maxBatchSize     int
		maxItemsPerBatch int
		items            []jsontext.Value
		want             []int
	}{
		"empty": {
			maxItemSize: 100, maxBatchSize: 1000, maxItemsPerBatch: 10,
		},
		"single entry": {
			maxItemSize: 100, maxBatchSize: 1000, maxItemsPerBatch: 10,
			items: []jsontext.Value{jsontext.Value(`{"a":1}`)},
			want:  []int{1},
		},
		"multiple entries, one batch": {
			maxItemSize: 100, maxBatchSize: 1000, maxItemsPerBatch: 10,
			items: []jsontext.Value{
				jsontext.Value(`{"a":1}`),
				jsontext.Value(`{"a":2}`),
				jsontext.Value(`{"a":3}`),
			},
			want: []int{3},
		},
		"drop oversized entry": {
			maxItemSize: 5, maxBatchSize: 1000, maxItemsPerBatch: 10,
			items: []jsontext.Value{jsontext.Value(`{"a":1}`)},
			want:  nil,
		},
		"splits when the item count limit is reached": {
			maxItemSize: 100, maxBatchSize: 1000, maxItemsPerBatch: 2,
			items: []jsontext.Value{
				jsontext.Value(`{"a":1}`),
				jsontext.Value(`{"a":2}`),
				jsontext.Value(`{"a":3}`),
			},
			want: []int{2, 1},
		},
		"splits when the batch size limit is reached": {
			maxItemSize: 9, maxBatchSize: 10, maxItemsPerBatch: 10,
			items: []jsontext.Value{
				jsontext.Value(`{"a":1}`),
				jsontext.Value(`{"a":2}`),
				jsontext.Value(`{"a":3}`),
			},
			want: []int{1, 1, 1},
		},
	}

	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			batcher, err := New(tc.maxItemSize, tc.maxBatchSize, tc.maxItemsPerBatch)
			require.NoError(t, err)

			in := make(chan jsontext.Value, len(tc.items))
			for _, item := range tc.items {
				in <- item
			}
			close(in)
			out := make(chan jsontext.Value, len(tc.want))

			err = batcher.Start(t.Context(), in, out)
			require.NoError(t, err)
			close(out)

			var got []jsontext.Value
			for v := range out {
				got = append(got, v)
			}

			var gotCounts []int
			for _, batch := range got {
				var items []jsontext.Value
				_ = json.Unmarshal(batch, &items)
				gotCounts = append(gotCounts, len(items))
			}
			assert.Equal(t, tc.want, gotCounts)
		})
	}
}
