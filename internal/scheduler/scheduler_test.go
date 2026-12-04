package scheduler

import (
	"testing"
)

func TestResolveJobTransition(t *testing.T) {
	tests := []struct {
		name      string
		needs     []string
		statusMap map[string]string
		want      string
	}{
		{
			name:      "no needs → queued immediately",
			needs:     []string{},
			statusMap: map[string]string{},
			want:      "queued",
		},
		{
			name:      "nil needs → queued immediately",
			needs:     nil,
			statusMap: map[string]string{},
			want:      "queued",
		},
		{
			name:      "all needs succeeded → queued",
			needs:     []string{"build"},
			statusMap: map[string]string{"build": "success"},
			want:      "queued",
		},
		{
			name:      "multiple needs all succeeded → queued",
			needs:     []string{"build", "lint"},
			statusMap: map[string]string{"build": "success", "lint": "success"},
			want:      "queued",
		},
		{
			name:      "one need failed → skipped",
			needs:     []string{"build"},
			statusMap: map[string]string{"build": "failure"},
			want:      "skipped",
		},
		{
			name:      "one need skipped → skipped",
			needs:     []string{"build"},
			statusMap: map[string]string{"build": "skipped"},
			want:      "skipped",
		},
		{
			name:      "mixed: one success, one failure → skipped",
			needs:     []string{"build", "lint"},
			statusMap: map[string]string{"build": "success", "lint": "failure"},
			want:      "skipped",
		},
		{
			name:      "need still pending → wait",
			needs:     []string{"build"},
			statusMap: map[string]string{"build": "pending"},
			want:      "wait",
		},
		{
			name:      "need still queued → wait",
			needs:     []string{"build"},
			statusMap: map[string]string{"build": "queued"},
			want:      "wait",
		},
		{
			name:      "need still running → wait",
			needs:     []string{"build"},
			statusMap: map[string]string{"build": "running"},
			want:      "wait",
		},
		{
			name:      "need not in map → wait",
			needs:     []string{"build"},
			statusMap: map[string]string{},
			want:      "wait",
		},
		{
			name:      "mixed: one success, one pending → wait",
			needs:     []string{"build", "lint"},
			statusMap: map[string]string{"build": "success", "lint": "pending"},
			want:      "wait",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveJobTransition(tc.needs, tc.statusMap)
			if got != tc.want {
				t.Errorf("resolveJobTransition(%v, %v) = %q, want %q", tc.needs, tc.statusMap, got, tc.want)
			}
		})
	}
}
