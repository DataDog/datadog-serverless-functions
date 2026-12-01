// Unless explicitly stated otherwise all files in this repository are licensed
// under the Apache License Version 2.0.
// This product includes software developed at Datadog (https://www.datadoghq.com/).
// Copyright 2026-Present Datadog, Inc.

package model

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"strings"
)

func extractFromMessage(message string) (Tags, string, string) {
	if !strings.Contains(message, TagsJSONKey) {
		return nil, "", message
	}

	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(message), &fields); err != nil {
		return nil, "", message
	}

	ddtagsRaw, ok := fields[TagsJSONKey]
	if !ok {
		return nil, "", message
	}

	var ddtagsStr string
	if err := json.Unmarshal(ddtagsRaw, &ddtagsStr); err != nil {
		return nil, "", message
	}

	ddtagsStr = strings.ReplaceAll(ddtagsStr, " ", "")

	var tags Tags
	var service string
	for tag := range strings.SplitSeq(ddtagsStr, TagSeparator) {
		if tag == "" {
			continue
		}

		v, found := CutKey(tag, ServiceKey)
		if found {
			if service == "" {
				service = v
			}
			continue
		}

		tags = append(tags, tag)
	}

	delete(fields, TagsJSONKey)

	newMessage, err := json.Marshal(fields)
	if err != nil {
		return nil, "", message
	}

	return tags, service, string(newMessage)
}
