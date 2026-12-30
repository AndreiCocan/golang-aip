package codes_test

import (
	"errors"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/codes"
)

func TestParseTimeZone(t *testing.T) {
	fakeLoader := func(name string) (*time.Location, error) {
		switch name {
		case "UTC", "America/New_York", "Europe/Zurich", "Etc/GMT+5":
			return time.FixedZone(name, 0), nil
		case "Returns/Nil":
			var nilLoc *time.Location
			var nilErr error
			return nilLoc, nilErr
		default:
			return nil, errors.New("unknown zone")
		}
	}

	tests := []struct {
		name       string
		input      string
		opts       []codes.TimeZoneOptions
		want       string
		wantErr    error
		wantReason string
		wantOptErr bool
	}{
		{name: "UTC default loader", input: "UTC", want: "UTC"},
		{name: "America/New_York fake loader", input: "America/New_York", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, want: "America/New_York"},
		{name: "Etc/GMT+5 fake loader", input: "Etc/GMT+5", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, want: "Etc/GMT+5"},
		{name: "reject empty", input: "", wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject Local", input: "Local", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject leading slash", input: "/UTC", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject trailing slash", input: "UTC/", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject double slash", input: "America//New_York", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject dot segment", input: "./UTC", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject dotdot segment", input: "../etc/passwd", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject posix prefix", input: "posix/UTC", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject right prefix", input: "right/UTC", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject whitespace", input: " UTC", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject unknown zone", input: "Mars/Olympus_Mons", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject loader returning nil location", input: "Returns/Nil", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}}, wantErr: codes.ErrInvalidTimeZone, wantReason: codes.ReasonInvalidTimeZone},
		{name: "reject invalid UTF-8", input: "UTC\xff", wantErr: codes.ErrInvalidUTF8, wantReason: codes.ReasonInvalidUTF8},
		{name: "zero option struct", input: "UTC", opts: []codes.TimeZoneOptions{{}}, want: "UTC"},
		{name: "allowlist uses configured loader", input: "America/New_York", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader}, {Allowed: []string{"America/New_York", "UTC"}}}, want: "America/New_York"},
		{name: "allowlist miss", input: "Europe/Zurich", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader, Allowed: []string{"America/New_York", "UTC"}}}, wantErr: codes.ErrNotAllowed, wantReason: codes.ReasonNotAllowed},
		{name: "allowlist invalid zone", input: "UTC", opts: []codes.TimeZoneOptions{{LocationLoader: fakeLoader, Allowed: []string{"Mars/Base"}}}, wantOptErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codes.ParseTimeZone(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseTimeZone(%q) unexpected error: %v", tc.input, err)
			}
			if got.IsZero() || got.String() != tc.want || got.Location() == nil {
				t.Errorf("got (%q, loc=%v, zero=%v), want %q", got.String(), got.Location(), got.IsZero(), tc.want)
			}
		})
	}
}

func TestTimeZoneZeroEqualAndMarshaling(t *testing.T) {
	var zero codes.TimeZone
	if !zero.IsZero() || zero.String() != "" || zero.Location() != nil {
		t.Fatalf("unexpected zero TimeZone: %+v", zero)
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	tz1 := codes.MustParseTimeZone("UTC")
	tz2 := codes.MustParseTimeZone("UTC", codes.TimeZoneOptions{
		LocationLoader: func(string) (*time.Location, error) {
			return time.FixedZone("UTC", 0), nil
		},
	})
	if !tz1.Equal(tz2) {
		t.Error("tz1.Equal(tz2) = false, want true")
	}

	b, err = tz1.MarshalText()
	if err != nil || string(b) != "UTC" {
		t.Fatalf("MarshalText() = (%q, %v), want UTC", b, err)
	}
	var decoded codes.TimeZone
	if err := decoded.UnmarshalText(b); err != nil || !decoded.Equal(tz1) {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, tz1)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("Local")); !errors.Is(err, codes.ErrInvalidTimeZone) {
		t.Errorf("UnmarshalText(Local) = %v, want ErrInvalidTimeZone", err)
	}

	var nilTZ *codes.TimeZone
	if err := nilTZ.UnmarshalText([]byte("UTC")); !errors.Is(err, codes.ErrInvalidTimeZone) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidTimeZone", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseTimeZone(Local) did not panic")
		}
	}()
	codes.MustParseTimeZone("Local")
}

func TestParseUTCOffset(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		opts        []codes.UTCOffsetOptions
		wantStr     string
		wantSeconds int
		wantErr     error
		wantReason  string
		wantOptErr  bool
	}{
		{name: "Z", input: "Z", wantStr: "Z", wantSeconds: 0},
		{name: "lowercase z default", input: "z", wantStr: "Z", wantSeconds: 0},
		{name: "+00:00", input: "+00:00", wantStr: "Z", wantSeconds: 0},
		{name: "+0000", input: "+0000", wantStr: "Z", wantSeconds: 0},
		{name: "+00", input: "+00", wantStr: "Z", wantSeconds: 0},
		{name: "+05:30", input: "+05:30", wantStr: "+05:30", wantSeconds: 5*3600 + 30*60},
		{name: "-05:00", input: "-05:00", wantStr: "-05:00", wantSeconds: -5 * 3600},
		{name: "+0530 basic", input: "+0530", wantStr: "+05:30", wantSeconds: 5*3600 + 30*60},
		{name: "-08 hour only", input: "-08", wantStr: "-08:00", wantSeconds: -8 * 3600},
		{name: "+18:00 upper bound", input: "+18:00", wantStr: "+18:00", wantSeconds: 18 * 3600},
		{name: "-18:00 lower bound", input: "-18:00", wantStr: "-18:00", wantSeconds: -18 * 3600},
		{name: "-00:00 with AllowNegativeZero", input: "-00:00", opts: []codes.UTCOffsetOptions{{AllowNegativeZero: true}}, wantStr: "Z", wantSeconds: 0},
		{name: "-00 with AllowNegativeZero", input: "-00", opts: []codes.UTCOffsetOptions{{AllowNegativeZero: true}}, wantStr: "Z", wantSeconds: 0},
		{name: "Z with ExtendedFormatOnly", input: "Z", opts: []codes.UTCOffsetOptions{{ExtendedFormatOnly: true}}, wantStr: "Z", wantSeconds: 0},
		{name: "+02:00 with ExtendedFormatOnly", input: "+02:00", opts: []codes.UTCOffsetOptions{{ExtendedFormatOnly: true}}, wantStr: "+02:00", wantSeconds: 2 * 3600},
		{name: "reject +0200 with ExtendedFormatOnly", input: "+0200", opts: []codes.UTCOffsetOptions{{ExtendedFormatOnly: true}}, wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject +02 with ExtendedFormatOnly", input: "+02", opts: []codes.UTCOffsetOptions{{ExtendedFormatOnly: true}}, wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject lowercase z with CaseSensitive", input: "z", opts: []codes.UTCOffsetOptions{{CaseSensitive: true}}, wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject -00:00 by default", input: "-00:00", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject -0000 by default", input: "-0000", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject -00 by default", input: "-00", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject +18:01", input: "+18:01", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject -18:01", input: "-18:01", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject +19:00", input: "+19:00", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject minutes 60", input: "+01:60", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject missing sign", input: "02:00", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject bad separator", input: "+02-00", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject empty", input: "", wantErr: codes.ErrInvalidUTCOffset, wantReason: codes.ReasonInvalidUTCOffset},
		{name: "reject invalid UTF-8", input: "+\xff:00", wantErr: codes.ErrInvalidUTF8, wantReason: codes.ReasonInvalidUTF8},
		{name: "zero option struct", input: "+02:00", opts: []codes.UTCOffsetOptions{{}}, wantStr: "+02:00", wantSeconds: 2 * 3600},
		{name: "allowlist matches canonical", input: "+0200", opts: []codes.UTCOffsetOptions{{Allowed: []string{"Z", "+02:00"}}}, wantStr: "+02:00", wantSeconds: 2 * 3600},
		{name: "allowlist miss", input: "-05:00", opts: []codes.UTCOffsetOptions{{Allowed: []string{"Z", "+02:00"}}}, wantErr: codes.ErrNotAllowed, wantReason: codes.ReasonNotAllowed},
		{name: "allowlist respects AllowNegativeZero across merged structs", input: "-00:00", opts: []codes.UTCOffsetOptions{{AllowNegativeZero: true}, {Allowed: []string{"-00:00"}}}, wantStr: "Z", wantSeconds: 0},
		{name: "allowlist invalid entry fails", input: "Z", opts: []codes.UTCOffsetOptions{{Allowed: []string{"+99:00"}}}, wantOptErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := codes.ParseUTCOffset(tc.input, tc.opts...)
			if tc.wantOptErr {
				assertInvalidOption(t, err)
				return
			}
			if tc.wantErr != nil {
				assertStatusError(t, err, tc.wantReason, tc.wantErr, "", "")
				return
			}
			if err != nil {
				t.Fatalf("ParseUTCOffset(%q) unexpected error: %v", tc.input, err)
			}
			if got.IsZero() {
				t.Error("IsZero() = true, want false")
			}
			if got.String() != tc.wantStr {
				t.Errorf("String() = %q, want %q", got.String(), tc.wantStr)
			}
			if got.Seconds() != tc.wantSeconds {
				t.Errorf("Seconds() = %d, want %d", got.Seconds(), tc.wantSeconds)
			}
			if got.Duration() != time.Duration(tc.wantSeconds)*time.Second {
				t.Errorf("Duration() = %v, want %v", got.Duration(), time.Duration(tc.wantSeconds)*time.Second)
			}
			fz := got.FixedZone()
			if fz == nil {
				t.Fatal("FixedZone() = nil, want non-nil")
			}
			_, off := time.Date(2026, 1, 1, 0, 0, 0, 0, fz).Zone()
			if off != tc.wantSeconds {
				t.Errorf("FixedZone offset = %d, want %d", off, tc.wantSeconds)
			}
		})
	}
}

func TestUTCOffsetZeroAndMarshaling(t *testing.T) {
	var zero codes.UTCOffset
	if !zero.IsZero() || zero.String() != "" || zero.Seconds() != 0 || zero.Duration() != 0 || zero.FixedZone() != nil {
		t.Fatalf("unexpected zero UTCOffset: %+v", zero)
	}
	b, err := zero.MarshalText()
	if err != nil || len(b) != 0 {
		t.Fatalf("zero.MarshalText() = (%q, %v), want empty nil", b, err)
	}

	off := codes.MustParseUTCOffset("+0530")
	b, err = off.MarshalText()
	if err != nil || string(b) != "+05:30" {
		t.Fatalf("MarshalText() = (%q, %v), want +05:30", b, err)
	}
	var decoded codes.UTCOffset
	if err := decoded.UnmarshalText(b); err != nil || decoded != off {
		t.Fatalf("UnmarshalText(%q) = (%v, %v), want %v", b, decoded, err, off)
	}
	if err := decoded.UnmarshalText(nil); err != nil || !decoded.IsZero() {
		t.Fatalf("UnmarshalText(nil) = (%v, %v), want zero", decoded, err)
	}
	if err := decoded.UnmarshalText([]byte("-00:00")); !errors.Is(err, codes.ErrInvalidUTCOffset) {
		t.Errorf("UnmarshalText(-00:00) = %v, want ErrInvalidUTCOffset", err)
	}

	var nilOff *codes.UTCOffset
	if err := nilOff.UnmarshalText([]byte("Z")); !errors.Is(err, codes.ErrInvalidUTCOffset) {
		t.Errorf("nil.UnmarshalText() = %v, want ErrInvalidUTCOffset", err)
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustParseUTCOffset(invalid) did not panic")
		}
	}()
	codes.MustParseUTCOffset("+25:00")
}

func BenchmarkParseUTCOffset(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		off, err := codes.ParseUTCOffset("+05:30")
		if err != nil || off.Seconds() != 19800 {
			b.Fatal(err)
		}
	}
}
