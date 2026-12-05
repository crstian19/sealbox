package config

import (
	"log/slog"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func env(pairs map[string]string) func(string) string {
	return func(k string) string { return pairs[k] }
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{
			name: "defaults",
			env:  map[string]string{},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo},
		},
		{
			name: "custom addr",
			env:  map[string]string{"SEALBOX_ADDR": ":9000"},
			want: Config{Addr: ":9000", MetricsAddr: ":9090", LogLevel: slog.LevelInfo},
		},
		{
			name: "custom metrics addr",
			env:  map[string]string{"SEALBOX_METRICS_ADDR": "127.0.0.1:9100"},
			want: Config{Addr: ":8080", MetricsAddr: "127.0.0.1:9100", LogLevel: slog.LevelInfo},
		},
		{
			name:    "metrics addr equal to app addr is invalid",
			env:     map[string]string{"SEALBOX_ADDR": ":9090"},
			wantErr: true,
		},
		{
			name:    "metrics addr without port is invalid",
			env:     map[string]string{"SEALBOX_METRICS_ADDR": "localhost"},
			wantErr: true,
		},
		{
			name: "host port addr",
			env:  map[string]string{"SEALBOX_ADDR": "127.0.0.1:8080"},
			want: Config{Addr: "127.0.0.1:8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo},
		},
		{
			name:    "addr without port is invalid",
			env:     map[string]string{"SEALBOX_ADDR": "localhost"},
			wantErr: true,
		},
		{
			name:    "addr with two ports is invalid",
			env:     map[string]string{"SEALBOX_ADDR": ":8080:9090"},
			wantErr: true,
		},
		{
			name: "debug log level",
			env:  map[string]string{"SEALBOX_LOG_LEVEL": "debug"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelDebug},
		},
		{
			name: "warn log level",
			env:  map[string]string{"SEALBOX_LOG_LEVEL": "warn"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelWarn},
		},
		{
			name: "log level is case insensitive",
			env:  map[string]string{"SEALBOX_LOG_LEVEL": "ERROR"},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelError},
		},
		{
			name:    "unknown log level is an error",
			env:     map[string]string{"SEALBOX_LOG_LEVEL": "loud"},
			wantErr: true,
		},
		{
			name: "empty log level falls back to info",
			env:  map[string]string{"SEALBOX_LOG_LEVEL": ""},
			want: Config{Addr: ":8080", MetricsAddr: ":9090", LogLevel: slog.LevelInfo},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(env(tt.env))
			if (err != nil) != tt.wantErr {
				t.Fatalf("Load() error = %v, wantErr %v", err, tt.wantErr)
			}
			if err != nil {
				return
			}
			if diff := cmp.Diff(got, tt.want); diff != "" {
				t.Errorf("Load() diff (-got +want):\n%s", diff)
			}
		})
	}
}
