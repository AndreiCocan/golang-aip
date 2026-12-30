package aipstatus

import "testing"

func TestCodeValuesAndProperties(t *testing.T) {
	tests := []struct {
		code       Code
		wantValue  int32
		wantName   string
		wantHTTP   int
		wantValid  bool
		wantIsErr  bool
		wantParsed bool
	}{
		{CodeOK, 0, "OK", 200, true, false, true},
		{CodeCancelled, 1, "CANCELLED", 499, true, true, true},
		{CodeUnknown, 2, "UNKNOWN", 500, true, true, true},
		{CodeInvalidArgument, 3, "INVALID_ARGUMENT", 400, true, true, true},
		{CodeDeadlineExceeded, 4, "DEADLINE_EXCEEDED", 504, true, true, true},
		{CodeNotFound, 5, "NOT_FOUND", 404, true, true, true},
		{CodeAlreadyExists, 6, "ALREADY_EXISTS", 409, true, true, true},
		{CodePermissionDenied, 7, "PERMISSION_DENIED", 403, true, true, true},
		{CodeResourceExhausted, 8, "RESOURCE_EXHAUSTED", 429, true, true, true},
		{CodeFailedPrecondition, 9, "FAILED_PRECONDITION", 400, true, true, true},
		{CodeAborted, 10, "ABORTED", 409, true, true, true},
		{CodeOutOfRange, 11, "OUT_OF_RANGE", 400, true, true, true},
		{CodeUnimplemented, 12, "UNIMPLEMENTED", 501, true, true, true},
		{CodeInternal, 13, "INTERNAL", 500, true, true, true},
		{CodeUnavailable, 14, "UNAVAILABLE", 503, true, true, true},
		{CodeDataLoss, 15, "DATA_LOSS", 500, true, true, true},
		{CodeUnauthenticated, 16, "UNAUTHENTICATED", 401, true, true, true},
		{Code(-1), -1, "CODE(-1)", 500, false, false, false},
		{Code(17), 17, "CODE(17)", 500, false, false, false},
		{Code(999), 999, "CODE(999)", 500, false, false, false},
	}

	for _, tt := range tests {
		t.Run(tt.wantName, func(t *testing.T) {
			if got := int32(tt.code); got != tt.wantValue {
				t.Errorf("int32(code) = %d, want %d", got, tt.wantValue)
			}
			if got := tt.code.String(); got != tt.wantName {
				t.Errorf("Code(%d).String() = %q, want %q", tt.code, got, tt.wantName)
			}
			if got := tt.code.HTTPStatus(); got != tt.wantHTTP {
				t.Errorf("Code(%d).HTTPStatus() = %d, want %d", tt.code, got, tt.wantHTTP)
			}
			if got := tt.code.Valid(); got != tt.wantValid {
				t.Errorf("Code(%d).Valid() = %v, want %v", tt.code, got, tt.wantValid)
			}
			if got := tt.code.IsError(); got != tt.wantIsErr {
				t.Errorf("Code(%d).IsError() = %v, want %v", tt.code, got, tt.wantIsErr)
			}

			parsed, ok := ParseCode(tt.wantName)
			if ok != tt.wantParsed {
				t.Errorf("ParseCode(%q) ok = %v, want %v", tt.wantName, ok, tt.wantParsed)
			}
			if tt.wantParsed && parsed != tt.code {
				t.Errorf("ParseCode(%q) = %v, want %v", tt.wantName, parsed, tt.code)
			}
		})
	}
}

func TestParseCodeInvalid(t *testing.T) {
	tests := []string{
		"",
		"ok",
		"not_found",
		"Not_Found",
		" NOT_FOUND",
		"NOT_FOUND ",
		"CANCELED",
		"CODE(0)",
		"UNKNOWN_ERROR",
	}

	for _, input := range tests {
		t.Run(input, func(t *testing.T) {
			got, ok := ParseCode(input)
			if ok {
				t.Errorf("ParseCode(%q) = (%v, true), want (_, false)", input, got)
			}
			if got != CodeOK {
				t.Errorf("ParseCode(%q) code = %v, want CodeOK", input, got)
			}
		})
	}
}
