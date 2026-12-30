package lifecycle

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

func TestExpirationMethods(t *testing.T) {
	t0 := time.Date(2025, 5, 1, 10, 0, 0, 0, time.UTC)
	exp := Expiration{ExpireTime: t0}

	var zero Expiration
	if zero.IsSet() {
		t.Errorf("zero.IsSet() = true, want false")
	}
	if zero.IsExpired(t0) {
		t.Errorf("zero.IsExpired(t0) = true, want false")
	}
	if got := zero.RemainingTTL(t0); got != 0 {
		t.Errorf("zero.RemainingTTL(t0) = %v, want 0", got)
	}

	if !exp.IsSet() {
		t.Errorf("exp.IsSet() = false, want true")
	}
	if exp.IsExpired(t0.Add(-time.Nanosecond)) {
		t.Errorf("exp.IsExpired(before) = true, want false")
	}
	if !exp.IsExpired(t0) {
		t.Errorf("exp.IsExpired(equal) = false, want true")
	}
	if !exp.IsExpired(t0.Add(time.Second)) {
		t.Errorf("exp.IsExpired(after) = false, want true")
	}
	if got := exp.RemainingTTL(t0.Add(-5 * time.Minute)); got != 5*time.Minute {
		t.Errorf("exp.RemainingTTL(before) = %v, want 5m", got)
	}
	if got := exp.RemainingTTL(t0); got != 0 {
		t.Errorf("exp.RemainingTTL(equal) = %v, want 0", got)
	}
	if got := exp.RemainingTTL(t0.Add(time.Minute)); got != 0 {
		t.Errorf("exp.RemainingTTL(after) = %v, want 0", got)
	}
}

func TestResolveExpiration(t *testing.T) {
	loc := time.FixedZone("UTC-5", -5*3600)
	nowLocal := time.Date(2025, 7, 1, 7, 0, 0, 0, loc)
	nowUTC := time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		now        time.Time
		in         ExpirationInput
		opts       []ExpirationOptions
		wantExpire time.Time
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:       "unset_returns_zero_expiration",
			now:        nowUTC,
			in:         ExpirationInput{},
			wantExpire: time.Time{},
		},
		{
			name:       "ttl_resolved_to_utc_expire_time",
			now:        nowLocal,
			in:         ExpirationInput{TTL: 2 * time.Hour},
			wantExpire: nowUTC.Add(2 * time.Hour),
		},
		{
			name:       "expire_time_normalized_to_utc",
			now:        nowUTC,
			in:         ExpirationInput{ExpireTime: nowLocal.Add(time.Hour)},
			wantExpire: nowUTC.Add(time.Hour),
		},
		{
			name:       "default_ttl_applied_when_unset",
			now:        nowUTC,
			in:         ExpirationInput{},
			opts:       []ExpirationOptions{{DefaultTTL: 24 * time.Hour}},
			wantExpire: nowUTC.Add(24 * time.Hour),
		},
		{
			name: "require_expiration_fails_when_unset",
			now:  nowUTC,
			in:   ExpirationInput{},
			opts: []ExpirationOptions{{RequireExpiration: true, Field: "expiration", ErrorDomain: "example.com/keys"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonExpirationRequired,
				cause:  ErrExpirationRequired,
				domain: "example.com/keys",
				field:  "expiration",
			},
		},
		{
			name: "both_expire_time_and_ttl_conflict",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: nowUTC.Add(time.Hour), TTL: time.Hour},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonExpirationConflict,
				cause:  ErrExpirationConflict,
			},
		},
		{
			name: "both_expire_time_and_explicit_zero_ttl_conflict",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: nowUTC.Add(time.Hour), HasTTL: true},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonExpirationConflict,
				cause:  ErrExpirationConflict,
			},
		},
		{
			name: "negative_ttl_rejected",
			now:  nowUTC,
			in:   ExpirationInput{TTL: -time.Second},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name: "explicit_zero_ttl_rejected_by_default",
			now:  nowUTC,
			in:   ExpirationInput{HasTTL: true},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name:       "explicit_zero_ttl_allowed_with_option",
			now:        nowUTC,
			in:         ExpirationInput{HasTTL: true},
			opts:       []ExpirationOptions{{AllowZeroTTL: true}},
			wantExpire: nowUTC,
		},
		{
			name: "ttl_below_min_rejected",
			now:  nowUTC,
			in:   ExpirationInput{TTL: 30 * time.Second},
			opts: []ExpirationOptions{{MinTTL: time.Minute}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name: "ttl_above_max_rejected",
			now:  nowUTC,
			in:   ExpirationInput{TTL: 2 * time.Hour},
			opts: []ExpirationOptions{{MaxTTL: time.Hour}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name: "ttl_overflow_year_9999_rejected",
			now:  time.Date(9999, 12, 31, 23, 0, 0, 0, time.UTC),
			in:   ExpirationInput{TTL: 2 * time.Hour},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidExpireTime,
				cause:  ErrInvalidExpireTime,
			},
		},
		{
			name: "past_expire_time_rejected_by_default",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: nowUTC.Add(-time.Second)},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidExpireTime,
				cause:  ErrInvalidExpireTime,
			},
		},
		{
			name:       "past_expire_time_allowed_with_option",
			now:        nowUTC,
			in:         ExpirationInput{ExpireTime: nowUTC.Add(-time.Minute)},
			opts:       []ExpirationOptions{{AllowPastExpireTime: true}},
			wantExpire: nowUTC.Add(-time.Minute),
		},
		{
			name: "equal_expire_time_rejected_without_allow_zero_ttl",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: nowUTC},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidExpireTime,
				cause:  ErrInvalidExpireTime,
			},
		},
		{
			name:       "equal_expire_time_allowed_with_allow_zero_ttl",
			now:        nowUTC,
			in:         ExpirationInput{ExpireTime: nowUTC},
			opts:       []ExpirationOptions{{AllowZeroTTL: true}},
			wantExpire: nowUTC,
		},
		{
			name: "expire_time_below_min_ttl_rejected",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: nowUTC.Add(30 * time.Second)},
			opts: []ExpirationOptions{{MinTTL: time.Minute}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidExpireTime,
				cause:  ErrInvalidExpireTime,
			},
		},
		{
			name: "expire_time_above_max_ttl_rejected",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: nowUTC.Add(2 * time.Hour)},
			opts: []ExpirationOptions{{MaxTTL: time.Hour}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidExpireTime,
				cause:  ErrInvalidExpireTime,
			},
		},
		{
			name: "expire_time_invalid_year_rejected",
			now:  nowUTC,
			in:   ExpirationInput{ExpireTime: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidExpireTime,
				cause:  ErrInvalidExpireTime,
			},
		},
		{
			name: "zero_now_fails",
			now:  time.Time{},
			in:   ExpirationInput{TTL: time.Minute},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: values.ReasonInvalidTimestamp,
				cause:  values.ErrInvalidTimestamp,
			},
		},
		{
			name:       "multiple_options_rejected",
			now:        nowUTC,
			opts:       []ExpirationOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "default_ttl_and_require_expiration_mutually_exclusive",
			now:        nowUTC,
			opts:       []ExpirationOptions{{DefaultTTL: time.Hour, RequireExpiration: true}},
			wantOptErr: true,
		},
		{
			name:       "allow_past_expire_time_and_min_ttl_mutually_exclusive",
			now:        nowUTC,
			opts:       []ExpirationOptions{{AllowPastExpireTime: true, MinTTL: time.Minute}},
			wantOptErr: true,
		},
		{
			name:       "negative_default_ttl",
			now:        nowUTC,
			opts:       []ExpirationOptions{{DefaultTTL: -time.Second}},
			wantOptErr: true,
		},
		{
			name:       "negative_min_ttl",
			now:        nowUTC,
			opts:       []ExpirationOptions{{MinTTL: -time.Second}},
			wantOptErr: true,
		},
		{
			name:       "negative_max_ttl",
			now:        nowUTC,
			opts:       []ExpirationOptions{{MaxTTL: -time.Second}},
			wantOptErr: true,
		},
		{
			name:       "min_greater_than_max",
			now:        nowUTC,
			opts:       []ExpirationOptions{{MinTTL: time.Hour, MaxTTL: time.Minute}},
			wantOptErr: true,
		},
		{
			name:       "default_less_than_min",
			now:        nowUTC,
			opts:       []ExpirationOptions{{MinTTL: time.Hour, DefaultTTL: time.Minute}},
			wantOptErr: true,
		},
		{
			name:       "default_greater_than_max",
			now:        nowUTC,
			opts:       []ExpirationOptions{{MaxTTL: time.Minute, DefaultTTL: time.Hour}},
			wantOptErr: true,
		},
		{
			name:       "invalid_field_option",
			now:        nowUTC,
			opts:       []ExpirationOptions{{Field: "  "}},
			wantOptErr: true,
		},
		{
			name:       "invalid_domain_option",
			now:        nowUTC,
			opts:       []ExpirationOptions{{ErrorDomain: "bad domain"}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveExpiration(tc.now, tc.in, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("ResolveExpiration() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("ResolveExpiration() unexpected error: %v", err)
			}
			if tc.wantExpire.IsZero() {
				if got.IsSet() {
					t.Errorf("got ExpireTime %v, want zero", got.ExpireTime)
				}
				return
			}
			if !got.ExpireTime.Equal(tc.wantExpire) || got.ExpireTime.Location() != time.UTC {
				t.Errorf("ExpireTime = %v (%v), want %v (UTC)", got.ExpireTime, got.ExpireTime.Location(), tc.wantExpire)
			}
		})
	}
}

func TestFromTTLSeconds(t *testing.T) {
	tests := []struct {
		name       string
		seconds    int64
		opts       []TTLOptions
		wantTTL    time.Duration
		wantStatus *statusExpectation
		wantOptErr bool
	}{
		{
			name:    "positive_seconds",
			seconds: 300,
			wantTTL: 5 * time.Minute,
		},
		{
			name:    "max_representable_seconds",
			seconds: maxTTLSeconds,
			wantTTL: time.Duration(maxTTLSeconds) * time.Second,
		},
		{
			name:    "overflow_seconds_rejected",
			seconds: maxTTLSeconds + 1,
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name:    "max_int64_overflow_rejected",
			seconds: math.MaxInt64,
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name:    "negative_seconds_rejected",
			seconds: -1,
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name:    "zero_seconds_rejected_by_default",
			seconds: 0,
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
			},
		},
		{
			name:    "zero_seconds_allowed_with_option",
			seconds: 0,
			opts:    []TTLOptions{{AllowZero: true}},
			wantTTL: 0,
		},
		{
			name:    "bounds_enforced",
			seconds: 120,
			opts:    []TTLOptions{{MaxTTL: time.Minute, Field: "ttl", ErrorDomain: "example.com/keys"}},
			wantStatus: &statusExpectation{
				code:   aipstatus.CodeInvalidArgument,
				reason: ReasonInvalidTTL,
				cause:  ErrInvalidTTL,
				domain: "example.com/keys",
				field:  "ttl",
			},
		},
		{
			name:       "multiple_options_rejected",
			seconds:    60,
			opts:       []TTLOptions{{}, {}},
			wantOptErr: true,
		},
		{
			name:       "invalid_option",
			seconds:    60,
			opts:       []TTLOptions{{MinTTL: -time.Second}},
			wantOptErr: true,
		},
		{
			name:       "conflicting_bounds_option",
			seconds:    60,
			opts:       []TTLOptions{{MinTTL: time.Hour, MaxTTL: time.Minute}},
			wantOptErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FromTTLSeconds(tc.seconds, tc.opts...)
			if tc.wantOptErr {
				if !errors.Is(err, ErrInvalidOption) {
					t.Fatalf("FromTTLSeconds() err = %v, want %v", err, ErrInvalidOption)
				}
				return
			}
			if tc.wantStatus != nil {
				assertStatusError(t, err, *tc.wantStatus)
				return
			}
			if err != nil {
				t.Fatalf("FromTTLSeconds() unexpected error: %v", err)
			}
			if !got.HasTTL {
				t.Errorf("HasTTL = false, want true")
			}
			if got.TTL != tc.wantTTL {
				t.Errorf("TTL = %v, want %v", got.TTL, tc.wantTTL)
			}
		})
	}
}

func BenchmarkResolveExpiration(b *testing.B) {
	now := time.Date(2025, 7, 1, 12, 0, 0, 0, time.UTC)
	in := ExpirationInput{TTL: time.Hour, HasTTL: true}

	b.ReportAllocs()
	for b.Loop() {
		exp, err := ResolveExpiration(now, in, ExpirationOptions{MinTTL: time.Minute, MaxTTL: 24 * time.Hour})
		if err != nil || !exp.IsSet() {
			b.Fatalf("unexpected result: exp=%+v err=%v", exp, err)
		}
	}
}
