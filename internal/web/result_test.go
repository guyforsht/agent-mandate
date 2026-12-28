package web

import "testing"

func TestResult(t *testing.T) {
	for status, want := range map[int]string{
		0: Unknown, 200: Done, 204: Done, 299: Done, 302: Unknown, 399: Unknown, 400: Failed, 409: Failed, 499: Failed, 500: Unknown, 502: Unknown,
	} {
		if got := Result(status); got != want {
			t.Errorf("Result(%d) = %q, want %q", status, got, want)
		}
	}
}
