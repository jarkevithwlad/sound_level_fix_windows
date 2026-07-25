//go:build windows && amd64

package main

import "testing"

func TestClampVolume(t *testing.T) {
	tests := []struct {
		name string
		in   float32
		want float32
	}{
		{name: "below zero", in: -0.5, want: 0},
		{name: "zero", in: 0, want: 0},
		{name: "middle", in: 0.42, want: 0.42},
		{name: "one", in: 1, want: 1},
		{name: "above one", in: 2, want: 1},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := clampVolume(test.in); got != test.want {
				t.Fatalf("clampVolume(%v) = %v; want %v", test.in, got, test.want)
			}
		})
	}
}

func TestTargetVolume(t *testing.T) {
	tests := []struct {
		name    string
		current float32
		dir     direction
		fine    bool
		want    float32
	}{
		{name: "whole up from integer", current: 0.42, dir: volumeUp, want: 0.43},
		{name: "whole down from integer", current: 0.42, dir: volumeDown, want: 0.41},
		{name: "whole up snaps fraction", current: 0.002, dir: volumeUp, want: 0.01},
		{name: "whole down snaps fraction", current: 0.018, dir: volumeDown, want: 0.01},
		{name: "fine up by one tenth point", current: 0.002, dir: volumeUp, fine: true, want: 0.003},
		{name: "fine down by one tenth point", current: 0.002, dir: volumeDown, fine: true, want: 0.001},
		{name: "whole clamp at maximum", current: 1, dir: volumeUp, want: 1},
		{name: "fine clamp at maximum", current: 1, dir: volumeUp, fine: true, want: 1},
		{name: "whole clamp at minimum", current: 0, dir: volumeDown, want: 0},
		{name: "fine clamp at minimum", current: 0, dir: volumeDown, fine: true, want: 0},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := targetVolume(test.current, test.dir, test.fine)
			if abs32(got-test.want) > 0.00001 {
				t.Fatalf("targetVolume(%v, %v, %t) = %v; want %v",
					test.current, test.dir, test.fine, got, test.want)
			}
		})
	}
}

func TestRequiredMuteAction(t *testing.T) {
	tests := []struct {
		name           string
		current        float32
		target         float32
		currentlyMuted bool
		dir            direction
		want           muteAction
	}{
		{
			name:    "mute when volume down reaches zero",
			current: 0.01,
			target:  0,
			dir:     volumeDown,
			want:    enableMute,
		},
		{
			name:           "unmute when volume up leaves muted zero",
			current:        0,
			target:         0.01,
			currentlyMuted: true,
			dir:            volumeUp,
			want:           disableMute,
		},
		{
			name:           "do not repeat mute at zero",
			current:        0,
			target:         0,
			currentlyMuted: true,
			dir:            volumeDown,
			want:           leaveMuteUnchanged,
		},
		{
			name:    "do not unmute an unmuted zero",
			current: 0,
			target:  0.01,
			dir:     volumeUp,
			want:    leaveMuteUnchanged,
		},
		{
			name:           "preserve mute away from zero",
			current:        0.42,
			target:         0.43,
			currentlyMuted: true,
			dir:            volumeUp,
			want:           leaveMuteUnchanged,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := requiredMuteAction(
				test.current,
				test.target,
				test.currentlyMuted,
				test.dir,
			)
			if got != test.want {
				t.Fatalf("requiredMuteAction(...) = %v; want %v", got, test.want)
			}
		})
	}
}

func TestFormatVolumeTenths(t *testing.T) {
	tests := []struct {
		value int
		want  string
	}{
		{value: 0, want: "0"},
		{value: 1, want: "0.1"},
		{value: 2, want: "0.2"},
		{value: 10, want: "1"},
		{value: 421, want: "42.1"},
		{value: 1000, want: "100"},
	}

	for _, test := range tests {
		if got := formatVolumeTenths(test.value); got != test.want {
			t.Errorf("formatVolumeTenths(%d) = %q; want %q", test.value, got, test.want)
		}
	}
}
