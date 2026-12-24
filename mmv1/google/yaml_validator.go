// Copyright 2024 Google Inc.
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

package google

import (
	"errors"
	"fmt"
	"log"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v4"
	"go.yaml.in/yaml/v4/plugin/aliasdata"
	"go.yaml.in/yaml/v4/plugin/mergekey"
)

// aliasAllowedSuffixes lists grandfathered product YAML paths permitted to use
// YAML aliases. Keep in sync with tools/template-check/mmv1lint/yaml_anchor.go.
// Do not add new entries without strong justification.
var aliasAllowedSuffixes = []string{
	// 75-variant feed details `exactly_one_of` union; inlining would add ~5.5k lines.
	"products/chronicle/Feed.yaml",
}

func isAliasAllowedPath(yamlPath string) bool {
	normalized := filepath.ToSlash(filepath.Clean(yamlPath))
	for _, suffix := range aliasAllowedSuffixes {
		if normalized == suffix || strings.HasSuffix(normalized, "/"+suffix) {
			return true
		}
	}
	return false
}

// A helper class to validate contents coming from YAML files.
type YamlValidator struct{}

func (v *YamlValidator) Parse(content []byte, obj interface{}, yamlPath string) {
	if err := v.ParseErr(content, obj, yamlPath); err != nil {
		log.Fatal(err)
	}
}

// ParseErr strictly loads a single YAML document into obj, enforcing known
// struct fields, unique mapping keys, disabled YAML merge keys, and (outside
// grandfathered paths) disabled YAML alias references.
func (v *YamlValidator) ParseErr(content []byte, obj interface{}, yamlPath string) error {
	opts := []yaml.Option{
		yaml.WithKnownFields(),
		yaml.WithUniqueKeys(),
		yaml.WithPlugin(mergekey.New(mergekey.WithDisable(true))),
	}
	if !isAliasAllowedPath(yamlPath) {
		noAliases, err := aliasdata.New(aliasdata.WithDisable(true))
		if err != nil {
			return fmt.Errorf("Cannot configure YAML alias policy for %s: %w", yamlPath, err)
		}
		opts = append(opts, yaml.WithPlugin(noAliases))
	}

	if err := yaml.Load(content, obj, opts...); err != nil {
		return formatYAMLParseError(yamlPath, err)
	}
	return nil
}

type yamlParseError struct {
	msg string
	err error
}

func (e *yamlParseError) Error() string { return e.msg }
func (e *yamlParseError) Unwrap() error { return e.err }

func formatLoadErrorDetail(yamlPath string, le *yaml.LoadError) string {
	var pos string
	switch {
	case le.Mark.Line > 0 && le.Mark.Column > 0:
		pos = fmt.Sprintf("%s:%d:%d", yamlPath, le.Mark.Line, le.Mark.Column)
	case le.Mark.Line > 0:
		pos = fmt.Sprintf("%s:%d", yamlPath, le.Mark.Line)
	default:
		pos = yamlPath
	}

	var b strings.Builder
	b.WriteString(pos)
	if le.Stage != "" {
		fmt.Fprintf(&b, " (%s)", le.Stage)
	}
	if le.ContextMsg != "" {
		fmt.Fprintf(&b, " [%s]", le.ContextMsg)
	}
	fmt.Fprintf(&b, ": %s", le.Message)
	return b.String()
}

func formatYAMLParseError(yamlPath string, err error) error {
	var loadErrs *yaml.LoadErrors
	if errors.As(err, &loadErrs) && len(loadErrs.Errors) > 0 {
		if len(loadErrs.Errors) == 1 {
			return &yamlParseError{
				msg: fmt.Sprintf("Cannot unmarshal data from file %s: %s", yamlPath, formatLoadErrorDetail(yamlPath, loadErrs.Errors[0])),
				err: err,
			}
		}
		var b strings.Builder
		fmt.Fprintf(&b, "Cannot unmarshal data from file %s:", yamlPath)
		for _, le := range loadErrs.Errors {
			b.WriteString("\n  ")
			b.WriteString(formatLoadErrorDetail(yamlPath, le))
		}
		return &yamlParseError{msg: b.String(), err: err}
	}

	var loadErr *yaml.LoadError
	if errors.As(err, &loadErr) {
		return &yamlParseError{
			msg: fmt.Sprintf("Cannot unmarshal data from file %s: %s", yamlPath, formatLoadErrorDetail(yamlPath, loadErr)),
			err: err,
		}
	}

	return fmt.Errorf("Cannot unmarshal data from file %s: %w", yamlPath, err)
}
