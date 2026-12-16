package main

import "testing"

func TestCalculateBatteryLife(t *testing.T) {
	got, err := calculateBatteryLife(map[string]any{
		"NominalChargeCapacity": int64(900),
		"DesignCapacity":        int64(1000),
	})
	if err != nil {
		t.Fatalf("calculateBatteryLife() error = %v", err)
	}
	if got != 90 {
		t.Fatalf("calculateBatteryLife() = %v, want 90", got)
	}
}

func TestCalculateBatteryLifeRoundsHalfUp(t *testing.T) {
	got, err := calculateBatteryLife(map[string]any{
		"NominalChargeCapacity": 1,
		"DesignCapacity":        8,
	})
	if err != nil {
		t.Fatalf("calculateBatteryLife() error = %v", err)
	}
	if got != 13 {
		t.Fatalf("calculateBatteryLife() = %d, want 13", got)
	}
}

func TestCalculateBatteryLifeRejectsInvalidCapacity(t *testing.T) {
	tests := []struct {
		name   string
		fields map[string]any
	}{
		{
			name: "missing nominal capacity",
			fields: map[string]any{
				"DesignCapacity": 1000,
			},
		},
		{
			name: "zero design capacity",
			fields: map[string]any{
				"NominalChargeCapacity": 900,
				"DesignCapacity":        0,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := calculateBatteryLife(tt.fields); err == nil {
				t.Fatal("calculateBatteryLife() error = nil, want an error")
			}
		})
	}
}
