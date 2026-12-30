package values_test

import (
	"math"
	"testing"
	"time"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/values"
)

func TestRange(t *testing.T) {
	r, err := values.NewRange(10, 20)
	if err != nil {
		t.Fatalf("NewRange(10, 20) = %v", err)
	}
	if r.Start() != 10 || r.End() != 20 || r.IsEmpty() {
		t.Fatalf("unexpected Range: %+v", r)
	}
	if !r.Contains(10) || !r.Contains(19) || r.Contains(9) || r.Contains(20) {
		t.Error("Range.Contains failed half-open boundary checks")
	}

	abut := values.MustNewRange(20, 30)
	if r.Overlaps(abut) || abut.Overlaps(r) {
		t.Error("abutting half-open ranges should not overlap")
	}
	overlap := values.MustNewRange(15, 25)
	if !r.Overlaps(overlap) || !overlap.Overlaps(r) {
		t.Error("overlapping half-open ranges should overlap")
	}

	empty, err := values.NewRange(10, 10)
	if err != nil || !empty.IsEmpty() || empty.Contains(10) || empty.Overlaps(r) {
		t.Fatalf("empty range mismatch: %+v err=%v", empty, err)
	}

	var zero values.Range[int]
	if !zero.IsEmpty() || zero.Contains(0) || zero.Overlaps(r) {
		t.Fatalf("unexpected zero Range: %+v", zero)
	}

	_, err = values.NewRange(10, 10, values.RangeOptions{NonEmpty: true})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "", "")
	_, err = values.NewRange(20, 10)
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "", "")
	_, err = values.NewRange(math.NaN(), 1.0)
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "", "")
	_, err = values.NewRange(1.0, math.NaN())
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "", "")

	fr := values.MustNewRange(0.0, 10.0)
	if fr.Contains(math.NaN()) {
		t.Error("Range.Contains(NaN) = true, want false")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustNewRange(invalid) did not panic")
		}
	}()
	values.MustNewRange(5, 1)
}

func TestInclusiveRange(t *testing.T) {
	r, err := values.NewInclusiveRange(1, 5)
	if err != nil {
		t.Fatalf("NewInclusiveRange(1, 5) = %v", err)
	}
	if r.First() != 1 || r.Last() != 5 {
		t.Fatalf("unexpected InclusiveRange: %+v", r)
	}
	if !r.Contains(1) || !r.Contains(5) || r.Contains(0) || r.Contains(6) {
		t.Error("InclusiveRange.Contains failed closed boundary checks")
	}

	touching := values.MustNewInclusiveRange(5, 10)
	if !r.Overlaps(touching) || !touching.Overlaps(r) {
		t.Error("touching closed ranges should overlap at shared endpoint")
	}
	disjoint := values.MustNewInclusiveRange(6, 10)
	if r.Overlaps(disjoint) || disjoint.Overlaps(r) {
		t.Error("disjoint closed ranges should not overlap")
	}

	single, err := values.NewInclusiveRange(7, 7)
	if err != nil || !single.Contains(7) {
		t.Fatalf("single-point InclusiveRange failed: %+v err=%v", single, err)
	}

	_, err = values.NewInclusiveRange(10, 5, values.RangeOptions{Field: "bounds"}, values.RangeOptions{ErrorDomain: "api.example.com"})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "bounds", "api.example.com")
	assertInvalidOption(t, func() error {
		_, err := values.NewInclusiveRange(1, 5, values.RangeOptions{Field: "   "})
		return err
	}())
	assertInvalidOption(t, func() error {
		_, err := values.NewInclusiveRange(1, 5, values.RangeOptions{ErrorDomain: "bad domain"})
		return err
	}())
	if _, err := values.NewInclusiveRange(1, 5, values.RangeOptions{}); err != nil {
		t.Fatalf("NewInclusiveRange with zero options failed: %v", err)
	}

	_, err = values.NewInclusiveRange(math.NaN(), 1.0)
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "", "")
	_, err = values.NewInclusiveRange(1.0, math.NaN())
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidRange, values.ErrInvalidRange, "", "")

	fr := values.MustNewInclusiveRange(0.0, 10.0)
	if fr.Contains(math.NaN()) {
		t.Error("InclusiveRange.Contains(NaN) = true, want false")
	}

	defer func() {
		if recover() == nil {
			t.Fatal("MustNewInclusiveRange(invalid) did not panic")
		}
	}()
	values.MustNewInclusiveRange(5, 1)
}

func TestInterval(t *testing.T) {
	t1 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 1, 1, 14, 0, 0, 0, time.UTC)

	locPlus2 := time.FixedZone("UTC+2", 2*3600)
	t1Plus2 := t1.In(locPlus2)
	t2Plus2 := t2.In(locPlus2)

	ivUTC := values.MustNewInterval(t1, t2)
	ivZone := values.MustNewInterval(t1Plus2, t2Plus2)
	if ivUTC != ivZone {
		t.Errorf("intervals with equivalent UTC instants should be ==: %+v vs %+v", ivUTC, ivZone)
	}

	now := time.Now()
	ivNow := values.MustNewInterval(now, now.Add(time.Hour))
	ivNowStripped := values.MustNewInterval(now.UTC().Round(0), now.Add(time.Hour).UTC().Round(0))
	if ivNow != ivNowStripped {
		t.Error("Interval did not strip monotonic clock for safe ==")
	}

	if ivUTC.Start() != t1 || ivUTC.End() != t2 || ivUTC.IsZero() || !ivUTC.IsBounded() || ivUTC.IsEmpty() {
		t.Fatalf("unexpected bounded Interval state: %+v", ivUTC)
	}
	if d, ok := ivUTC.Duration(); !ok || d != 2*time.Hour {
		t.Errorf("Duration() = (%v, %v), want (2h, true)", d, ok)
	}
	if !ivUTC.Contains(t1) || ivUTC.Contains(t2) || ivUTC.Contains(t1.Add(-time.Nanosecond)) || ivUTC.Contains(time.Time{}) {
		t.Error("Interval.Contains failed boundary checks")
	}

	abut := values.MustNewInterval(t2, t3)
	if ivUTC.Overlaps(abut) || abut.Overlaps(ivUTC) {
		t.Error("abutting intervals should not overlap")
	}
	overlap := values.MustNewInterval(t1.Add(time.Hour), t3)
	if !ivUTC.Overlaps(overlap) || !overlap.Overlaps(ivUTC) {
		t.Error("overlapping intervals should overlap")
	}

	var unbounded values.Interval
	if !unbounded.IsZero() || unbounded.IsBounded() || unbounded.IsEmpty() {
		t.Fatalf("unexpected unbounded Interval: %+v", unbounded)
	}
	if _, ok := unbounded.Duration(); ok {
		t.Error("unbounded.Duration() ok = true, want false")
	}
	if !unbounded.Contains(t1) || !unbounded.Overlaps(ivUTC) || !ivUTC.Overlaps(unbounded) {
		t.Error("unbounded interval should contain and overlap bounded non-empty interval")
	}

	halfLeft := values.MustNewInterval(time.Time{}, t2)
	halfRight := values.MustNewInterval(t2, time.Time{})
	if halfLeft.Overlaps(halfRight) || halfRight.Overlaps(halfLeft) {
		t.Error("(-inf, t2) and [t2, +inf) should not overlap")
	}
	halfRightOverlap := values.MustNewInterval(t1, time.Time{})
	if !halfLeft.Overlaps(halfRightOverlap) {
		t.Error("(-inf, t2) and [t1, +inf) should overlap")
	}

	empty := values.MustNewInterval(t1, t1)
	if !empty.IsEmpty() || empty.Contains(t1) || empty.Overlaps(unbounded) {
		t.Error("empty interval [t1, t1) should not contain or overlap anything")
	}

	_, err := values.NewInterval(t2, t1)
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidInterval, values.ErrInvalidInterval, "", "")
	_, err = values.NewInterval(t1, t1, values.IntervalOptions{NonEmpty: true})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidInterval, values.ErrInvalidInterval, "", "")
	_, err = values.NewInterval(time.Time{}, t2, values.IntervalOptions{Bounded: true})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidInterval, values.ErrInvalidInterval, "", "")
	_, err = values.NewInterval(t1, time.Time{}, values.IntervalOptions{Bounded: true}, values.IntervalOptions{Field: "window"})
	assertStatusError(t, err, aipstatus.CodeInvalidArgument, values.ReasonInvalidInterval, values.ErrInvalidInterval, "window", "")

	defer func() {
		if recover() == nil {
			t.Fatal("MustNewInterval(invalid) did not panic")
		}
	}()
	values.MustNewInterval(t2, t1)
}
