// Package devicecolor translates a device's raw DeviceColor/DeviceEnclosureColor
// values into human-readable spec colors using rules loaded from a JSON file.
package devicecolor

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
)

// Rule is a single matched condition -> readable color result.
type Rule struct {
	ConditionDeviceColor          string
	ConditionDeviceEnclosureColor string
	DeviceSpecColor               string
	DeviceSpecFrontColor          string
	DeviceSpecBackColor           string
}

type rawRule struct {
	Condition struct {
		DeviceColor          string `json:"DeviceColor"`
		DeviceEnclosureColor string `json:"DeviceEnclosureColor"`
	} `json:"condition"`
	Result struct {
		DeviceSpecColor      string `json:"DeviceSpecColor"`
		DeviceSpecFrontColor string `json:"DeviceSpecFrontColor"`
		DeviceSpecBackColor  string `json:"DeviceSpecBackColor"`
	} `json:"result"`
}

var (
	loadOnce sync.Once
	rules    map[string][]Rule
	loadErr  error
)

// Load reads and parses the device color rule file once; later calls reuse the cached result.
func Load(path string) error {
	loadOnce.Do(func() {
		rules, loadErr = load(path)
	})
	return loadErr
}

func load(path string) (map[string][]Rule, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var raw map[string][]rawRule
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}

	parsed := make(map[string][]Rule, len(raw))
	for productType, rawRules := range raw {
		converted := make([]Rule, 0, len(rawRules))
		for _, rr := range rawRules {
			conditionColor := normalize(rr.Condition.DeviceColor)
			conditionEnclosure := normalize(rr.Condition.DeviceEnclosureColor)
			// mirror the reference implementation: rules without both conditions never match.
			if conditionColor == "" || conditionEnclosure == "" {
				continue
			}
			converted = append(converted, Rule{
				ConditionDeviceColor:          conditionColor,
				ConditionDeviceEnclosureColor: conditionEnclosure,
				DeviceSpecColor:               rr.Result.DeviceSpecColor,
				DeviceSpecFrontColor:          rr.Result.DeviceSpecFrontColor,
				DeviceSpecBackColor:           rr.Result.DeviceSpecBackColor,
			})
		}
		if len(converted) > 0 {
			// product type lookup is case-insensitive, so key on the normalized form.
			parsed[normalize(productType)] = converted
		}
	}
	return parsed, nil
}

func normalize(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// Lookup returns the readable spec colors for productType/deviceColor/deviceEnclosureColor,
// if a matching rule was loaded.
func Lookup(productType, deviceColor, deviceEnclosureColor string) (Rule, bool) {
	if strings.TrimSpace(productType) == "" {
		return Rule{}, false
	}
	if strings.TrimSpace(deviceColor) == "" && strings.TrimSpace(deviceEnclosureColor) == "" {
		return Rule{}, false
	}

	productRules, ok := rules[normalize(productType)]
	if !ok {
		return Rule{}, false
	}

	normalizedColor := normalize(deviceColor)
	normalizedEnclosure := normalize(deviceEnclosureColor)

	for _, rule := range productRules {
		if rule.ConditionDeviceColor == normalizedColor && rule.ConditionDeviceEnclosureColor == normalizedEnclosure {
			return rule, true
		}
	}
	return Rule{}, false
}
