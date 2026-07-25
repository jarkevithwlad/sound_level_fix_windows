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

func TestShouldClearAutoMute(t *testing.T) {
	tests := []struct {
		name          string
		dir           direction
		beforeVolume  float32
		windowsVolume float32
		targetVolume  float32
		beforeMuted   bool
		windowsMuted  bool
		want          bool
	}{
		{
			name:          "Windows auto-muted while correcting two to one",
			dir:           volumeDown,
			beforeVolume:  0.02,
			windowsVolume: 0,
			targetVolume:  0.01,
			windowsMuted:  true,
			want:          true,
		},
		{
			name:          "preserve user mute",
			dir:           volumeDown,
			beforeVolume:  0.02,
			windowsVolume: 0,
			targetVolume:  0.01,
			beforeMuted:   true,
			windowsMuted:  true,
			want:          false,
		},
		{
			name:          "zero target stays muted",
			dir:           volumeDown,
			beforeVolume:  0.01,
			windowsVolume: 0,
			targetVolume:  0,
			windowsMuted:  true,
			want:          false,
		},
		{
			name:          "volume up does not manage mute",
			dir:           volumeUp,
			beforeVolume:  0,
			windowsVolume: 0.02,
			targetVolume:  0.01,
			windowsMuted:  true,
			want:          false,
		},
		{
			name:          "no mute to clear",
			dir:           volumeDown,
			beforeVolume:  0.02,
			windowsVolume: 0,
			targetVolume:  0.01,
			windowsMuted:  false,
			want:          false,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := shouldClearAutoMute(
				test.dir,
				test.beforeVolume,
				test.windowsVolume,
				test.targetVolume,
				test.beforeMuted,
				test.windowsMuted,
			)
			if got != test.want {
				t.Fatalf("shouldClearAutoMute(...) = %t; want %t", got, test.want)
			}
		})
	}
}
