//go:build windows

package main

import (
	"reflect"
	"testing"
)

func TestServiceFlagArgs(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{
			name: "service name and link verb",
			args: []string{defaultServiceName, "link", "--data-dir", `C:\ProgramData\Suncrow\agent`},
			want: []string{"--data-dir", `C:\ProgramData\Suncrow\agent`},
		},
		{
			name: "link verb without service name",
			args: []string{"link", "--data-dir", "data", "--server-name", "panel.example"},
			want: []string{"--data-dir", "data", "--server-name", "panel.example"},
		},
		{
			name: "flags only",
			args: []string{"--data-dir", "data"},
			want: []string{"--data-dir", "data"},
		},
		{
			name: "empty",
			args: nil,
			want: nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := serviceFlagArgs(tc.args)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("serviceFlagArgs(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}
