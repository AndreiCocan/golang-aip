package values_test

import (
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

func TestNormalizeAndValidateTimestamp(t *testing.T) {
	if got := values.NormalizeTimestamp(time.Time{}); !got.IsZero() {
		t.Errorf("NormalizeTimestamp(zero) = %v, want zero", got)
	}

	now := time.Now()
	normNow := values.NormalizeTimestamp(now)
	if normNow.Location() != time.UTC {
		t.Errorf("NormalizeTimestamp location = %v, want UTC", normNow.Location())
	}
	if normNow != normNow.Round(0) {
		t.Errorf("NormalizeTimestamp did not strip monotonic clock: %v", normNow)
	}

	t1 := time.Date(2026, 6, 15, 12, 0, 0, 0, time.FixedZone("UTC+2", 2*3600))
	t2 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	if values.NormalizeTimestamp(t1) != t2 {
		t.Errorf("NormalizeTimestamp(%v) = %v, want %v", t1, values.NormalizeTimestamp(t1), t2)
	}

	minT := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	maxT := time.Date(2026, 12, 31, 23, 59, 59, 0, time.UTC)

	tests := []struct {
		name       string
		input      time.Time
		opts       []values.TimestampOptions
		wantErr    error
		wantOptErr bool
	}{
		{name: "valid timestamp", input: t2},
		{name: "zero rejected by default", input: time.Time{}, wantErr: values.ErrInvalidTimestamp},
		{name: "zero allowed with option", input: time.Time{}, opts: []values.TimestampOptions{{AllowZero: true, Min: minT}}},
		{name: "within bounds", input: t2, opts: []values.TimestampOptions{{Min: minT, Max: maxT}}},
		{name: "within bounds merged across structs", input: t2, opts: []values.TimestampOptions{{Min: minT}, {Max: maxT}}},
		{name: "before min", input: minT.Add(-time.Second), opts: []values.TimestampOptions{{Min: minT}}, wantErr: values.ErrInvalidTimestamp},
		{name: "after max", input: maxT.Add(time.Second), opts: []values.TimestampOptions{{Max: maxT}}, wantErr: values.ErrInvalidTimestamp},
		{name: "year 0 rejected", input: time.Date(0, 12, 31, 0, 0, 0, 0, time.UTC), wantErr: values.ErrInvalidTimestamp},
		{name: "year 10000 rejected", input: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), wantErr: values.ErrInvalidTimestamp},
		{name: "min after max invalid", input: t2, opts: []values.TimestampOptions{{Min: maxT, Max: minT}}, wantOptErr: true},
		{name: "min after max across structs invalid", input: t2, opts: []values.TimestampOptions{{Min: maxT}, {Max: minT}}, wantOptErr: true},
		{name: "zero option struct", input: t2, opts: []values.TimestampOptions{{}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := values.ValidateTimestamp(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidTimestamp, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ValidateTimestamp unexpected error: %v", err)
			}
		})
	}
}

func TestValidateDuration(t *testing.T) {
	tests := []struct {
		name       string
		input      time.Duration
		opts       []values.DurationOptions
		wantErr    error
		wantOptErr bool
	}{
		{name: "zero valid", input: 0},
		{name: "positive valid", input: 5 * time.Second},
		{name: "negative rejected by default", input: -time.Second, wantErr: values.ErrInvalidDuration},
		{name: "negative allowed with AllowNegative", input: -5 * time.Second, opts: []values.DurationOptions{{AllowNegative: true}}},
		{name: "within bounds", input: 5 * time.Second, opts: []values.DurationOptions{{Min: time.Second, Max: 10 * time.Second}}},
		{name: "below min", input: 500 * time.Millisecond, opts: []values.DurationOptions{{Min: time.Second}}, wantErr: values.ErrInvalidDuration},
		{name: "above max", input: 11 * time.Second, opts: []values.DurationOptions{{Max: 10 * time.Second}}, wantErr: values.ErrInvalidDuration},
		{name: "negative bounds with AllowNegative", input: -3 * time.Second, opts: []values.DurationOptions{{AllowNegative: true, Min: -5 * time.Second, Max: -time.Second}}},
		{name: "negative bounds merged across structs", input: -3 * time.Second, opts: []values.DurationOptions{{AllowNegative: true}, {Min: -5 * time.Second, Max: -time.Second}}},
		{name: "negative min without AllowNegative fails", input: time.Second, opts: []values.DurationOptions{{Min: -time.Second}}, wantOptErr: true},
		{name: "negative max without AllowNegative fails", input: time.Second, opts: []values.DurationOptions{{Max: -time.Second}}, wantOptErr: true},
		{name: "min > max fails", input: time.Second, opts: []values.DurationOptions{{Min: 5 * time.Second, Max: time.Second}}, wantOptErr: true},
		{name: "zero option struct", input: time.Second, opts: []values.DurationOptions{{}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := values.ValidateDuration(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidDuration, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ValidateDuration(%v) unexpected error: %v", tc.input, err)
			}
		})
	}
}
