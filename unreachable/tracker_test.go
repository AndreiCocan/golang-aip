package unreachable

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/resourcename"
)

func TestNewTrackerConfigValidation(t *testing.T) {
	locPat := resourcename.MustCompile("projects/{project}/locations/{location}")
	bookPat := resourcename.MustCompile("projects/{project}/locations/{location}/books/{book}")
	bookDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.googleapis.com/Book"),
		Patterns: []*resourcename.Pattern{bookPat},
	})
	upFn := func(name string) (string, bool) {
		i := strings.LastIndex(name, "/")
		if i <= 0 {
			return "", false
		}
		j := strings.LastIndex(name[:i], "/")
		if j <= 0 {
			return "", false
		}
		return name[:j], true
	}

	tests := []struct {
		name       string
		cfg        Config
		wantErr    error
		wantStatus bool
		wantField  string
		wantReason string
	}{
		{
			name: "defaults",
		},
		{
			name: "wildcard parent with ReturnPartialSuccess=true",
			cfg: Config{
				RequestParent:        "projects/p/locations/-",
				ReturnPartialSuccess: new(true),
			},
		},
		{
			name: "concrete parent with ReturnPartialSuccess=false",
			cfg: Config{
				RequestParent:        "projects/p/locations/us-east1",
				ReturnPartialSuccess: new(false),
			},
		},
		{
			name: "concrete parent with ReturnPartialSuccess=true and AllowNonWildcardParent",
			cfg: Config{
				RequestParent:          "projects/p/locations/us-east1",
				ReturnPartialSuccess:   new(true),
				AllowNonWildcardParent: true,
			},
		},
		{
			name: "valid patterns, descriptors, upscope, threshold",
			cfg: Config{
				Patterns:         []*resourcename.Pattern{locPat, bookPat},
				Descriptors:      []*resourcename.Descriptor{bookDesc},
				UpScope:          upFn,
				UpScopeThreshold: 3,
				ErrorDomain:      "example.com/books",
				Field:            "partial",
			},
		},
		{
			name: "concrete parent with ReturnPartialSuccess=true rejected as client error",
			cfg: Config{
				RequestParent:        "projects/p/locations/us-east1",
				ReturnPartialSuccess: new(true),
			},
			wantErr:    ErrPartialSuccessNotSupported,
			wantStatus: true,
			wantField:  "return_partial_success",
			wantReason: ReasonPartialSuccessNotSupported,
		},
		{
			name: "concrete parent with ReturnPartialSuccess=true respects Field",
			cfg: Config{
				RequestParent:        "projects/p/locations/us-east1",
				ReturnPartialSuccess: new(true),
				Field:                "custom_partial",
			},
			wantErr:    ErrPartialSuccessNotSupported,
			wantStatus: true,
			wantField:  "custom_partial",
			wantReason: ReasonPartialSuccessNotSupported,
		},
		{
			name:    "invalid request parent full name",
			cfg:     Config{RequestParent: "//library.googleapis.com/projects/p/locations/-"},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "UpScopeThreshold without UpScope",
			cfg:     Config{UpScopeThreshold: 3},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "UpScopeThreshold == 1",
			cfg:     Config{UpScope: upFn, UpScopeThreshold: 1},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "UpScopeThreshold < 0",
			cfg:     Config{UpScope: upFn, UpScopeThreshold: -2},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "MaxUnreachable < 0",
			cfg:     Config{MaxUnreachable: -1},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "MaxUnreachable + DisableMaxUnreachable",
			cfg:     Config{MaxUnreachable: 10, DisableMaxUnreachable: true},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "Patterns nil entry",
			cfg:     Config{Patterns: []*resourcename.Pattern{locPat, nil}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "Patterns uninitialized entry",
			cfg:     Config{Patterns: []*resourcename.Pattern{{}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "Descriptors nil entry",
			cfg:     Config{Descriptors: []*resourcename.Descriptor{bookDesc, nil}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "Descriptors uninitialized entry",
			cfg:     Config{Descriptors: []*resourcename.Descriptor{{}}},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "invalid error domain",
			cfg:     Config{ErrorDomain: "bad domain"},
			wantErr: ErrInvalidOption,
		},
		{
			name:    "blank field",
			cfg:     Config{Field: "  "},
			wantErr: ErrInvalidOption,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := NewTracker(tc.cfg)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NewTracker() error = %v, want %v", err, tc.wantErr)
				}
				if tc.wantStatus {
					st, ok := aipstatus.FromError(err)
					if !ok {
						t.Fatalf("expected *aipstatus.Error, got %T", err)
					}
					if st.Code() != aipstatus.CodeInvalidArgument {
						t.Fatalf("code = %v, want INVALID_ARGUMENT", st.Code())
					}
					if st.ErrorInfo().Reason != tc.wantReason {
						t.Fatalf("reason = %q, want %q", st.ErrorInfo().Reason, tc.wantReason)
					}
					br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
					if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != tc.wantField {
						t.Fatalf("BadRequest = %+v, want field %q", br, tc.wantField)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("NewTracker() unexpected error: %v", err)
			}
			if tr == nil {
				t.Fatal("NewTracker() returned nil tracker")
			}
		})
	}

	t.Run("defensive copies of Patterns, Descriptors, and ReturnPartialSuccess", func(t *testing.T) {
		pats := []*resourcename.Pattern{bookPat}
		descs := []*resourcename.Descriptor{bookDesc}
		allow := true
		tr := MustNewTracker(Config{
			Patterns:             pats,
			Descriptors:          descs,
			RequestParent:        "projects/p/locations/-",
			ReturnPartialSuccess: &allow,
		})
		pats[0] = nil
		descs[0] = nil
		allow = false
		if err := tr.Add("projects/p/locations/us-east1/books/b1"); err != nil {
			t.Fatalf("Add() after caller mutation failed: %v", err)
		}
	})
}

func TestMustNewTrackerPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("MustNewTracker() did not panic on invalid config")
		}
	}()
	_ = MustNewTracker(Config{MaxUnreachable: -1})
}

func TestTrackerZeroValueAndNilSafety(t *testing.T) {
	var tr Tracker
	if !tr.Empty() || tr.Len() != 0 || tr.List() != nil || tr.Truncated() {
		t.Fatal("zero Tracker should start empty and non-truncated")
	}
	if err := tr.Add("projects/p/locations/us-east1"); err != nil {
		t.Fatalf("zero Tracker.Add() error = %v", err)
	}
	if tr.Empty() || tr.Len() != 1 {
		t.Fatalf("zero Tracker after Add: Empty=%v Len=%d", tr.Empty(), tr.Len())
	}
	list := tr.List()
	if diff := cmp.Diff([]string{"projects/p/locations/us-east1"}, list); diff != "" {
		t.Fatalf("List() mismatch (-want +got):\n%s", diff)
	}
	list[0] = "mutated"
	if diff := cmp.Diff([]string{"projects/p/locations/us-east1"}, tr.List()); diff != "" {
		t.Fatalf("List() mutation leaked into tracker:\n%s", diff)
	}

	tr.Reset()
	if !tr.Empty() || tr.Len() != 0 || tr.Truncated() {
		t.Fatal("Reset() did not clear tracker")
	}

	var nilTr *Tracker
	if !nilTr.Empty() || nilTr.Len() != 0 || nilTr.List() != nil || nilTr.Truncated() {
		t.Fatal("nil Tracker read accessors returned unexpected values")
	}
	nilTr.Reset()
	if err := nilTr.Add("projects/p/locations/us-east1"); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("nil Tracker.Add() error = %v, want %v", err, ErrInvalidOption)
	}
}

func TestTrackerNameValidation(t *testing.T) {
	tr := MustNewTracker(Config{})
	invalid := []string{
		"",
		"books",
		"//library.googleapis.com/projects/p/locations/us-east1",
		"https://library.googleapis.com/projects/p/locations/us-east1",
		"/projects/p/locations/us-east1",
		"projects/p/locations/-",
		"projects/p/locations/us-east1/",
	}
	for _, raw := range invalid {
		err := tr.Add(raw)
		if !errors.Is(err, ErrInvalidResourceName) {
			t.Errorf("Add(%q) error = %v, want %v", raw, err, ErrInvalidResourceName)
		}
		if _, isStatus := aipstatus.FromError(err); isStatus {
			t.Errorf("Add(%q) returned *aipstatus.Error; expected plain error wrapping ErrInvalidResourceName", raw)
		}
	}

	bookPat := resourcename.MustCompile("projects/{project}/locations/{location}/books/{book}")
	bookDesc := resourcename.MustNewDescriptor(resourcename.DescriptorConfig{
		Type:     resourcename.MustParseResourceType("library.googleapis.com/Book"),
		Patterns: []*resourcename.Pattern{bookPat},
	})
	descTracker := MustNewTracker(Config{Descriptors: []*resourcename.Descriptor{bookDesc}})
	if err := descTracker.Add("projects/p/locations/us-east1/books/b1"); err != nil {
		t.Fatalf("Add(book) error = %v", err)
	}
	if err := descTracker.Add("projects/p/locations/us-east1"); err != nil {
		t.Fatalf("Add(parent location) error = %v", err)
	}
	if err := descTracker.Add("projects/p/other/x"); !errors.Is(err, ErrInvalidResourceName) {
		t.Fatalf("Add(unmatched) error = %v, want %v", err, ErrInvalidResourceName)
	}

	patTracker := MustNewTracker(Config{Patterns: []*resourcename.Pattern{bookPat}})
	if err := patTracker.Add("projects/p/locations/us-east1/books/b1"); err != nil {
		t.Fatalf("patTracker.Add(book) error = %v", err)
	}
	if err := patTracker.Add("projects/p/locations/us-east1"); !errors.Is(err, ErrInvalidResourceName) {
		t.Fatalf("patTracker.Add(location) error = %v, want %v", err, ErrInvalidResourceName)
	}
}

func TestTrackerSegmentBoundarySubsumption(t *testing.T) {
	tr := MustNewTracker(Config{})
	mustAdd := func(name string) {
		t.Helper()
		if err := tr.Add(name); err != nil {
			t.Fatalf("Add(%q) error = %v", name, err)
		}
	}

	mustAdd("projects/p/locations/us-east1/books/1")
	mustAdd("projects/p/locations/us-east1/books/2")
	mustAdd("projects/p/locations/us-east10/books/1")
	mustAdd("projects/p/locations/us-east1")
	mustAdd("projects/p/locations/us-east1/books/3")
	mustAdd("projects/p/locations/us-east1")

	want := []string{
		"projects/p/locations/us-east1",
		"projects/p/locations/us-east10/books/1",
	}
	if diff := cmp.Diff(want, tr.List()); diff != "" {
		t.Fatalf("List() mismatch (-want +got):\n%s", diff)
	}
}

func TestTrackerSoleParentAndBrownfieldFailFast(t *testing.T) {
	backendErr := errors.New("backend timeout")

	t.Run("concrete parent sole-parent fail-all", func(t *testing.T) {
		tr := MustNewTracker(Config{
			RequestParent:          "projects/p/locations/us-east1",
			ReturnPartialSuccess:   new(true),
			AllowNonWildcardParent: true,
		})
		if err := tr.Add("projects/p/locations/us-east1/books/1"); err != nil {
			t.Fatalf("child Add() unexpected error: %v", err)
		}
		if err := tr.Add("projects/p/locations/us-east10"); err != nil {
			t.Fatalf("sibling prefix Add() unexpected error: %v", err)
		}

		err := tr.Record("projects/p/locations/us-east1", backendErr)
		if !errors.Is(err, backendErr) {
			t.Fatalf("Record(sole parent, cause) = %v, want %v", err, backendErr)
		}

		err = tr.Add("projects/p/locations/us-east1")
		if !errors.Is(err, ErrSoleParentUnreachable) {
			t.Fatalf("Add(sole parent) = %v, want %v", err, ErrSoleParentUnreachable)
		}
		if aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
			t.Fatalf("code = %v, want UNAVAILABLE", aipstatus.CodeOf(err))
		}

		err = tr.Add("projects/p")
		if !errors.Is(err, ErrSoleParentUnreachable) {
			t.Fatalf("Add(ancestor of sole parent) = %v, want %v", err, ErrSoleParentUnreachable)
		}
	})

	t.Run("wildcard parent covering ancestor fails all", func(t *testing.T) {
		tr := MustNewTracker(Config{
			RequestParent:        "projects/p/locations/-",
			ReturnPartialSuccess: new(true),
		})
		if err := tr.Add("projects/p/locations/us-east1"); err != nil {
			t.Fatalf("Add(location under wildcard) error = %v", err)
		}
		err := tr.Add("projects/p")
		if !errors.Is(err, ErrSoleParentUnreachable) {
			t.Fatalf("Add(covering project) = %v, want %v", err, ErrSoleParentUnreachable)
		}
		if aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
			t.Fatalf("code = %v, want UNAVAILABLE", aipstatus.CodeOf(err))
		}
	})

	t.Run("brownfield return_partial_success=false fails fast", func(t *testing.T) {
		tr := MustNewTracker(Config{
			RequestParent:        "projects/p/locations/-",
			ReturnPartialSuccess: new(false),
		})
		err := tr.Record("projects/p/locations/us-east1", backendErr)
		if !errors.Is(err, backendErr) {
			t.Fatalf("Record(cause) = %v, want %v", err, backendErr)
		}
		err = tr.Add("projects/p/locations/us-east1")
		if !errors.Is(err, ErrPartialSuccessDisabled) {
			t.Fatalf("Add() = %v, want %v", err, ErrPartialSuccessDisabled)
		}
		if aipstatus.CodeOf(err) != aipstatus.CodeUnavailable {
			t.Fatalf("code = %v, want UNAVAILABLE", aipstatus.CodeOf(err))
		}
		if !tr.Empty() {
			t.Fatal("failed brownfield Record must not mutate tracker")
		}
	})
}

func TestTrackerUpScopeThresholdOverflowAndBounds(t *testing.T) {
	parentUpScope := func(name string) (string, bool) {
		parts := strings.Split(name, "/")
		if len(parts) <= 2 {
			return "", false
		}
		return strings.Join(parts[:len(parts)-2], "/"), true
	}

	t.Run("threshold collapse and requestParent bound", func(t *testing.T) {
		tr := MustNewTracker(Config{
			RequestParent:    "projects/p/locations/-",
			UpScope:          parentUpScope,
			UpScopeThreshold: 2,
		})
		for _, name := range []string{
			"projects/p/locations/us-west1/books/1",
			"projects/p/locations/us-west1/books/2",
			"projects/p/locations/us-east1/books/1",
			"projects/p/locations/us-east1/books/2",
		} {
			if err := tr.Add(name); err != nil {
				t.Fatalf("Add(%q) error = %v", name, err)
			}
		}

		want := []string{
			"projects/p/locations/us-east1",
			"projects/p/locations/us-west1",
		}
		if diff := cmp.Diff(want, tr.List()); diff != "" {
			t.Fatalf("List() mismatch (-want +got):\n%s", diff)
		}
		if tr.Truncated() {
			t.Fatal("expected Truncated() = false")
		}
	})

	t.Run("concrete requestParent blocks up-scoping to parent itself", func(t *testing.T) {
		tr := MustNewTracker(Config{
			RequestParent:          "projects/p/locations/us-east1",
			ReturnPartialSuccess:   new(true),
			AllowNonWildcardParent: true,
			UpScope:                parentUpScope,
			UpScopeThreshold:       2,
		})
		if err := tr.Add("projects/p/locations/us-east1/books/1"); err != nil {
			t.Fatal(err)
		}
		if err := tr.Add("projects/p/locations/us-east1/books/2"); err != nil {
			t.Fatal(err)
		}
		want := []string{
			"projects/p/locations/us-east1/books/1",
			"projects/p/locations/us-east1/books/2",
		}
		if diff := cmp.Diff(want, tr.List()); diff != "" {
			t.Fatalf("List() should not collapse into requestParent (-want +got):\n%s", diff)
		}
	})

	t.Run("overflow up-scope avoids truncation then truncates when bounded", func(t *testing.T) {
		tr := MustNewTracker(Config{
			RequestParent:  "projects/p/locations/-",
			MaxUnreachable: 2,
			UpScope:        parentUpScope,
		})
		if err := tr.Add("projects/p/locations/us-west1/books/1"); err != nil {
			t.Fatal(err)
		}
		if err := tr.Add("projects/p/locations/us-east1/books/1"); err != nil {
			t.Fatal(err)
		}
		if err := tr.Add("projects/p/locations/us-west1/books/2"); err != nil {
			t.Fatal(err)
		}
		want := []string{
			"projects/p/locations/us-east1/books/1",
			"projects/p/locations/us-west1",
		}
		if diff := cmp.Diff(want, tr.List()); diff != "" {
			t.Fatalf("after overflow upscope mismatch (-want +got):\n%s", diff)
		}
		if tr.Truncated() {
			t.Fatal("expected Truncated() = false after successful overflow upscope")
		}

		if err := tr.Add("projects/p/locations/eu-west1/books/1"); err != nil {
			t.Fatal(err)
		}
		if !tr.Truncated() {
			t.Fatal("expected Truncated() = true when cap cannot be satisfied")
		}
		if tr.Len() != 2 {
			t.Fatalf("Len() = %d, want 2", tr.Len())
		}
	})

	t.Run("zonal to regional non-prefix up-scope", func(t *testing.T) {
		zoneToRegion := func(name string) (string, bool) {
			idx := strings.LastIndex(name, "-")
			if idx <= strings.LastIndex(name, "/") {
				return "", false
			}
			return name[:idx], true
		}
		tr := MustNewTracker(Config{
			RequestParent:    "projects/p/locations/-",
			UpScope:          zoneToRegion,
			UpScopeThreshold: 2,
		})
		if err := tr.Add("projects/p/locations/us-west1-a"); err != nil {
			t.Fatal(err)
		}
		if err := tr.Add("projects/p/locations/us-west1-b"); err != nil {
			t.Fatal(err)
		}
		want := []string{"projects/p/locations/us-west1"}
		if diff := cmp.Diff(want, tr.List()); diff != "" {
			t.Fatalf("zonal to regional collapse mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("DisableMaxUnreachable allows exceeding default cap", func(t *testing.T) {
		tr := MustNewTracker(Config{DisableMaxUnreachable: true})
		for i := range DefaultMaxUnreachable + 25 {
			if err := tr.Add(fmt.Sprintf("projects/p/locations/loc-%d", i)); err != nil {
				t.Fatal(err)
			}
		}
		if tr.Len() != DefaultMaxUnreachable+25 || tr.Truncated() {
			t.Fatalf("Len=%d Truncated=%v, want %d false", tr.Len(), tr.Truncated(), DefaultMaxUnreachable+25)
		}
	})
}

func TestTrackerConcurrentAccess(t *testing.T) {
	tr := MustNewTracker(Config{
		RequestParent:  "projects/p/locations/-",
		MaxUnreachable: 50,
	})

	var wg sync.WaitGroup
	for g := range 8 {
		worker := g
		wg.Go(func() {
			for i := range 40 {
				name := fmt.Sprintf("projects/p/locations/loc-%d/books/b-%d", worker, i)
				if err := tr.Add(name); err != nil {
					t.Errorf("Add(%q) error = %v", name, err)
				}
				_ = tr.Len()
				_ = tr.Empty()
				_ = tr.Truncated()
				if i%10 == 0 {
					_ = tr.List()
				}
			}
		})
	}
	wg.Wait()

	if tr.Len() != 50 || !tr.Truncated() {
		t.Fatalf("after concurrent adds: Len=%d Truncated=%v, want 50 true", tr.Len(), tr.Truncated())
	}
}

func BenchmarkTrackerAdd(b *testing.B) {
	names := make([]string, 64)
	for i := range names {
		names[i] = fmt.Sprintf("projects/p/locations/us-east1/books/book-%d", i)
	}

	b.ReportAllocs()
	for b.Loop() {
		tr := MustNewTracker(Config{RequestParent: "projects/p/locations/-"})
		for _, name := range names {
			if err := tr.Add(name); err != nil {
				b.Fatal(err)
			}
		}
		_ = tr.List()
	}
}

func BenchmarkTrackerAddWithUpScope(b *testing.B) {
	names := make([]string, 64)
	for i := range names {
		names[i] = fmt.Sprintf("projects/p/locations/loc-%d/books/book-%d", i%8, i)
	}
	upScope := func(name string) (string, bool) {
		i := strings.LastIndexByte(name, '/')
		if i <= 0 {
			return "", false
		}
		j := strings.LastIndexByte(name[:i], '/')
		if j <= 0 {
			return "", false
		}
		return name[:j], true
	}

	b.ReportAllocs()
	for b.Loop() {
		tr := MustNewTracker(Config{
			RequestParent:    "projects/p/locations/-",
			UpScope:          upScope,
			UpScopeThreshold: 4,
		})
		for _, name := range names {
			if err := tr.Add(name); err != nil {
				b.Fatal(err)
			}
		}
		_ = tr.List()
	}
}
