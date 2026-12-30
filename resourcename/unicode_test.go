package resourcename

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/AndreiCocan/golang-aip/aipstatus"
)

func TestUnicodeVersion(t *testing.T) {
	if UnicodeVersion == "" {
		t.Fatal("UnicodeVersion must not be empty")
	}
}

func TestIsNFC(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want bool
	}{
		{
			name: "empty string",
			in:   "",
			want: true,
		},
		{
			name: "pure ASCII",
			in:   "les-miserables-123",
			want: true,
		},
		{
			name: "composed Latin NFC",
			in:   "estar\u00e9",
			want: true,
		},
		{
			name: "decomposed Latin NFD",
			in:   "estare\u0301",
			want: false,
		},
		{
			name: "ASCII prefix before NFD combining mark",
			in:   "abcdefge\u0301",
			want: false,
		},
		{
			name: "ASCII prefix before NFC non-ASCII",
			in:   "abcdefg\u00e9",
			want: true,
		},
		{
			name: "leading non-ASCII NFC",
			in:   "\u00e9clair",
			want: true,
		},
		{
			name: "leading combining mark NFC",
			in:   "\u0301abc",
			want: true,
		},
		{
			name: "base with non-combining mark already NFC",
			in:   "x\u0301",
			want: true,
		},
		{
			name: "decomposed base with two combining marks NFD",
			in:   "a\u0323\u0308",
			want: false,
		},
		{
			name: "reordered combining marks already NFC",
			in:   "\u1ea1\u0308",
			want: true,
		},
		{
			name: "non-canonical mark order NFD",
			in:   "q\u0307\u0323",
			want: false,
		},
		{
			name: "canonical mark order NFC",
			in:   "q\u0323\u0307",
			want: true,
		},
		{
			name: "Hangul precomposed NFC",
			in:   "\ud55c\uae00",
			want: true,
		},
		{
			name: "Hangul decomposed jamo NFD",
			in:   "\u1112\u1161\u11ab\u1100\u1173\u11af",
			want: false,
		},
		{
			name: "singleton Ohm sign not NFC",
			in:   "\u2126",
			want: false,
		},
		{
			name: "Greek Omega NFC",
			in:   "\u03a9",
			want: true,
		},
		{
			name: "Angstrom sign not NFC",
			in:   "\u212b",
			want: false,
		},
		{
			name: "CJK ideographs NFC",
			in:   "\u65e5\u672c\u8a9e",
			want: true,
		},
		{
			name: "valid UTF-8 replacement character",
			in:   "\ufffd",
			want: true,
		},
		{
			name: "invalid UTF-8 single byte",
			in:   "\xff",
			want: false,
		},
		{
			name: "invalid UTF-8 after ASCII",
			in:   "abc\xfe",
			want: false,
		},
		{
			name: "invalid UTF-8 truncated sequence",
			in:   "abc\xc3",
			want: false,
		},
		{
			name: "invalid UTF-8 overlong encoding",
			in:   "\xc0\xaf",
			want: false,
		},
		{
			name: "invalid UTF-8 surrogate half",
			in:   "\xed\xa0\x80",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := IsNFC(tc.in)
			if got != tc.want {
				t.Errorf("IsNFC(%q) = %v, want %v", tc.in, got, tc.want)
			}
		})
	}
}

func TestNormalizeNFC(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "empty string",
			in:   "",
			want: "",
		},
		{
			name: "pure ASCII",
			in:   "book-123",
			want: "book-123",
		},
		{
			name: "already NFC",
			in:   "estar\u00e9",
			want: "estar\u00e9",
		},
		{
			name: "NFD Latin to NFC",
			in:   "estare\u0301",
			want: "estar\u00e9",
		},
		{
			name: "non-canonical combining marks reordered",
			in:   "q\u0307\u0323",
			want: "q\u0323\u0307",
		},
		{
			name: "Hangul jamo to precomposed",
			in:   "\u1112\u1161\u11ab\u1100\u1173\u11af",
			want: "\ud55c\uae00",
		},
		{
			name: "singleton Ohm to Omega",
			in:   "\u2126",
			want: "\u03a9",
		},
		{
			name: "Angstrom to A-ring",
			in:   "\u212b",
			want: "\u00c5",
		},
		{
			name: "valid replacement character preserved",
			in:   "a\ufffdb",
			want: "a\ufffdb",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeNFC(tc.in)
			if err != nil {
				t.Fatalf("NormalizeNFC(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("NormalizeNFC(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if !IsNFC(got) {
				t.Errorf("IsNFC(NormalizeNFC(%q)) = false, want true", tc.in)
			}
			again, err := NormalizeNFC(got)
			if err != nil {
				t.Fatalf("idempotent NormalizeNFC(%q) unexpected error: %v", got, err)
			}
			if again != got {
				t.Errorf("NormalizeNFC not idempotent: %q != %q", again, got)
			}
		})
	}
}

func TestNormalizeNFCInvalidUTF8(t *testing.T) {
	inputs := []string{
		"\xff",
		"abc\xfe",
		"caf\xc3",
		"\xc0\xaf",
		"\xed\xa0\x80",
	}

	for _, in := range inputs {
		got, err := NormalizeNFC(in)
		if got != "" {
			t.Errorf("NormalizeNFC(%q) string = %q, want empty", in, got)
		}
		assertInvalidUTF8Status(t, err)
	}
}

func TestCodePointCount(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want int
	}{
		{
			name: "empty",
			in:   "",
			want: 0,
		},
		{
			name: "ASCII",
			in:   "hello-world",
			want: 11,
		},
		{
			name: "NFC accented word",
			in:   "estar\u00e9",
			want: 6,
		},
		{
			name: "NFD accented word",
			in:   "estare\u0301",
			want: 7,
		},
		{
			name: "4-byte supplementary code points",
			in:   "\U0001f600\U0001f680",
			want: 2,
		},
		{
			name: "mixed ASCII and multi-byte",
			in:   "a\u00e9\u65e5\U0001f600z",
			want: 5,
		},
		{
			name: "valid UTF-8 replacement character",
			in:   "a\ufffdb",
			want: 3,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CodePointCount(tc.in)
			if err != nil {
				t.Fatalf("CodePointCount(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("CodePointCount(%q) = %d, want %d", tc.in, got, tc.want)
			}
		})
	}
}

func TestCodePointCountInvalidUTF8(t *testing.T) {
	inputs := []string{
		"\xff",
		"hello\x80world",
		"prefix\xe2\x82",
		"\xf4\x90\x80\x80",
	}

	for _, in := range inputs {
		got, err := CodePointCount(in)
		if got != 0 {
			t.Errorf("CodePointCount(%q) = %d, want 0", in, got)
		}
		assertInvalidUTF8Status(t, err)
	}
}

func assertInvalidUTF8Status(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("got nil error, want invalid UTF-8 status error")
	}
	if !errors.Is(err, ErrInvalidUTF8) {
		t.Errorf("errors.Is(err, ErrInvalidUTF8) = false for %v", err)
	}
	if !errors.Is(err, aipstatus.MatchCode(aipstatus.CodeInvalidArgument)) {
		t.Errorf("status code = %v, want %v", aipstatus.CodeOf(err), aipstatus.CodeInvalidArgument)
	}
	if !errors.Is(err, aipstatus.MatchReason(DefaultErrorDomain, ReasonInvalidUTF8)) {
		t.Errorf("errors.Is(err, MatchReason(%q, %q)) = false for %v", DefaultErrorDomain, ReasonInvalidUTF8, err)
	}
	info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
	if !ok {
		t.Fatalf("ErrorInfo missing from %v", err)
	}
	wantInfo := aipstatus.ErrorInfo{
		Reason: ReasonInvalidUTF8,
		Domain: DefaultErrorDomain,
	}
	if diff := cmp.Diff(wantInfo, info); diff != "" {
		t.Errorf("ErrorInfo mismatch (-want +got):\n%s", diff)
	}
}

func BenchmarkIsNFCASCII(b *testing.B) {
	input := "publishers-123-books-les-miserables-vol-1"
	b.ReportAllocs()
	for b.Loop() {
		if !IsNFC(input) {
			b.Fatal("expected NFC")
		}
	}
}

func BenchmarkIsNFCUnicodeNFC(b *testing.B) {
	input := "les-mis\u00e9rables-\u65e5\u672c\u8a9e-estar\u00e9"
	b.ReportAllocs()
	for b.Loop() {
		if !IsNFC(input) {
			b.Fatal("expected NFC")
		}
	}
}

func BenchmarkIsNFCUnicodeNFD(b *testing.B) {
	input := "les-mise\u0301rables-estare\u0301"
	b.ReportAllocs()
	for b.Loop() {
		if IsNFC(input) {
			b.Fatal("expected non-NFC")
		}
	}
}

func BenchmarkNormalizeNFCASCII(b *testing.B) {
	input := "publishers-123-books-les-miserables-vol-1"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := NormalizeNFC(input); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNormalizeNFCAlreadyNFC(b *testing.B) {
	input := "les-mis\u00e9rables-\u65e5\u672c\u8a9e-estar\u00e9"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := NormalizeNFC(input); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkNormalizeNFCNFD(b *testing.B) {
	input := strings.Repeat("estare\u0301-", 4) + "fin"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := NormalizeNFC(input); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCodePointCountASCII(b *testing.B) {
	input := "publishers-123-books-les-miserables-vol-1"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := CodePointCount(input); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCodePointCountUnicode(b *testing.B) {
	input := "les-mis\u00e9rables-\u65e5\u672c\u8a9e-estar\u00e9"
	b.ReportAllocs()
	for b.Loop() {
		if _, err := CodePointCount(input); err != nil {
			b.Fatal(err)
		}
	}
}
