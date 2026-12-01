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

const (
	KeyValueSeparator = ":"
	TagSeparator      = ","
)

const (
	EnvKey              = "env"
	ForwarderNameKey    = "forwardername"
	ForwarderVersionKey = "forwarder_version"
	FunctionNameKey     = "functionname"
	ServiceKey          = "service"
	SourceOverriddenKey = "source_overridden"
)

type Tags []string

func (t Tags) MarshalJSON() ([]byte, error) {
	return json.Marshal(strings.Join(t, TagSeparator))
}

func (t *Tags) UnmarshalJSON(data []byte) error {
	var s string

	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	if s == "" {
		*t = nil
		return nil
	}

	*t = strings.Split(s, TagSeparator)
	return nil
}

func (t *Tags) Add(key, value string) {
	*t = append(*t, key+KeyValueSeparator+value)
}

func (t *Tags) Has(key string) bool {
	for _, tag := range *t {
		if _, found := CutKey(tag, key); found {
			return true
		}
	}
	return false
}

func CutKey(tag, key string) (string, bool) {
	return strings.CutPrefix(tag, key+KeyValueSeparator)
}

func ParseTags(raw string) (service string, tags Tags) {
	if raw == "" {
		return "", nil
	}

	for tag := range strings.SplitSeq(raw, TagSeparator) {
		value, found := CutKey(tag, ServiceKey)
		if found {
			if service == "" {
				service = value
			}
			continue
		}
		tags = append(tags, tag)
	}

	return service, tags
}

func maybeExtract(content string) (tags Tags, service string, message string) {
	message = content

	if !strings.Contains(content, TagsJSONKey) {
		return nil, "", message
	}

	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(content), &fields); err != nil {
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
	message = string(newMessage)

	return tags, service, message
}
