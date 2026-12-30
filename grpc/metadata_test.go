package aipgrpc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/grpc/metadata"

	"github.com/AndreiCocan/golang-aip/aipstatus"
	"github.com/AndreiCocan/golang-aip/codes"
	"github.com/AndreiCocan/golang-aip/fields"
)

func TestExtractFieldMask(t *testing.T) {
	var nilCtx context.Context
	if mask, err := ExtractFieldMask(nilCtx); !errors.Is(err, ErrInvalidOption) || !mask.IsOmitted() {
		t.Fatalf("ExtractFieldMask(nil) = (%v, %v), want (Omitted, ErrInvalidOption)", mask, err)
	}

	invalidOpts := []struct {
		name string
		opts []FieldMaskOptions
	}{
		{"whitespace_domain", []FieldMaskOptions{{ErrorDomain: "bad domain"}}},
		{"space_in_key", []FieldMaskOptions{{MetadataKey: "bad key"}}},
		{"slash_in_key", []FieldMaskOptions{{MetadataKey: "bad/key"}}},
		{"bin_suffix_lower", []FieldMaskOptions{{MetadataKey: "mask-bin"}}},
		{"bin_suffix_upper", []FieldMaskOptions{{MetadataKey: "MASK-BIN"}}},
		{"negative_max_len", []FieldMaskOptions{{MaxLength: -5}}},
		{"invalid_parse_options", []FieldMaskOptions{{ParseOptions: fields.ParseOptions{MaxPaths: -1}}}},
		{"multiple_opts", []FieldMaskOptions{{}, {}}},
	}
	for _, tc := range invalidOpts {
		t.Run("invalid_opt_"+tc.name, func(t *testing.T) {
			if _, err := ExtractFieldMask(t.Context(), tc.opts...); !errors.Is(err, ErrInvalidOption) {
				t.Fatalf("ExtractFieldMask() error = %v, want %v", err, ErrInvalidOption)
			}
		})
	}

	t.Run("no_metadata_returns_omitted", func(t *testing.T) {
		mask, err := ExtractFieldMask(t.Context())
		if err != nil || !mask.IsOmitted() {
			t.Fatalf("ExtractFieldMask() = (%v, %v), want (Omitted, nil)", mask, err)
		}
	})

	t.Run("absent_key_returns_omitted", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("other-key", "val"))
		mask, err := ExtractFieldMask(ctx)
		if err != nil || !mask.IsOmitted() {
			t.Fatalf("ExtractFieldMask() = (%v, %v), want (Omitted, nil)", mask, err)
		}
	})

	t.Run("empty_value_returns_empty_mask", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, " \t "))
		mask, err := ExtractFieldMask(ctx)
		if err != nil || mask.IsOmitted() || !mask.IsEmpty() {
			t.Fatalf("ExtractFieldMask() = (%v, %v), want (Empty, nil)", mask, err)
		}
	})

	t.Run("single_and_multi_value_and_custom_key", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
			MetadataKeyFieldMask, " title ",
			MetadataKeyFieldMask, "author.name",
		))
		mask, err := ExtractFieldMask(ctx, FieldMaskOptions{})
		if err != nil {
			t.Fatalf("ExtractFieldMask() error = %v", err)
		}
		if want := fields.MustParse("title,author.name"); !mask.Equal(want) {
			t.Fatalf("mask = %v, want %v", mask, want)
		}

		customCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs("x-custom.mask_1", "name,display_name"))
		customMask, err := ExtractFieldMask(customCtx, FieldMaskOptions{MetadataKey: "X-Custom.Mask_1"})
		if err != nil {
			t.Fatalf("ExtractFieldMask(custom) error = %v", err)
		}
		if want := fields.MustParse("name,display_name"); !customMask.Equal(want) {
			t.Fatalf("customMask = %v, want %v", customMask, want)
		}
	})

	t.Run("parse_options_and_domain_forwarded", func(t *testing.T) {
		ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, "a,b"))
		_, err := ExtractFieldMask(ctx, FieldMaskOptions{
			ErrorDomain:  "library.googleapis.com",
			ParseOptions: fields.ParseOptions{MaxPaths: 1},
		})
		if err == nil {
			t.Fatalf("expected error for exceeding max paths")
		}
		statusErr, ok := aipstatus.FromError(err)
		if !ok {
			t.Fatalf("expected *aipstatus.Error, got %T", err)
		}
		if statusErr.ErrorInfo().Domain != "library.googleapis.com" {
			t.Errorf("Domain = %q, want library.googleapis.com", statusErr.ErrorInfo().Domain)
		}
		br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
		if !ok || len(br.FieldViolations) == 0 || br.FieldViolations[0].Field != MetadataKeyFieldMask {
			t.Errorf("BadRequest = %+v", br)
		}
	})

	t.Run("invalid_utf8_and_too_long", func(t *testing.T) {
		badUTF8Ctx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, string([]byte{0xff, 0xfe})))
		_, err := ExtractFieldMask(badUTF8Ctx)
		if !errors.Is(err, ErrInvalidUTF8) {
			t.Fatalf("error = %v, want %v", err, ErrInvalidUTF8)
		}
		if info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err); !ok || info.Reason != ReasonInvalidUTF8 {
			t.Errorf("ErrorInfo = (%+v, %v), want reason %s", info, ok, ReasonInvalidUTF8)
		}

		longSingle := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyFieldMask, "title,author"))
		_, err = ExtractFieldMask(longSingle, FieldMaskOptions{MaxLength: 5})
		if !errors.Is(err, ErrFieldMaskTooLong) {
			t.Fatalf("single too long error = %v, want %v", err, ErrFieldMaskTooLong)
		}
		if info, ok := aipstatus.DetailAs[aipstatus.ErrorInfo](err); !ok || info.Reason != ReasonFieldMaskTooLong || info.Metadata["max_length"] != "5" {
			t.Errorf("ErrorInfo = %+v", info)
		}

		longMulti := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
			MetadataKeyFieldMask, "title",
			MetadataKeyFieldMask, "author",
		))
		_, err = ExtractFieldMask(longMulti, FieldMaskOptions{MaxLength: 11})
		if !errors.Is(err, ErrFieldMaskTooLong) {
			t.Fatalf("multi too long error = %v, want %v", err, ErrFieldMaskTooLong)
		}
		mask, err := ExtractFieldMask(longMulti, FieldMaskOptions{MaxLength: 12})
		if err != nil || !mask.Equal(fields.MustParse("title,author")) {
			t.Fatalf("exact boundary ExtractFieldMask() = (%v, %v)", mask, err)
		}
	})
}

func TestSetFieldMask(t *testing.T) {
	var nilCtx context.Context
	if _, err := SetFieldMask(nilCtx, fields.MustParse("title")); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("SetFieldMask(nil) error = %v, want %v", err, ErrInvalidOption)
	}
	for _, badKey := range []string{"bad key", "mask-bin", "MASK-BIN"} {
		if _, err := SetFieldMask(t.Context(), fields.MustParse("title"), SetFieldMaskOptions{MetadataKey: badKey}); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("SetFieldMask(badKey=%q) error = %v, want %v", badKey, err, ErrInvalidOption)
		}
	}
	if _, err := SetFieldMask(t.Context(), fields.MustParse("title"), SetFieldMaskOptions{}, SetFieldMaskOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("SetFieldMask(multiple opts) error = %v, want %v", err, ErrInvalidOption)
	}

	t.Run("omitted_is_noop_when_absent_and_deletes_without_mutating_parent", func(t *testing.T) {
		base := t.Context()
		got, err := SetFieldMask(base, fields.Omitted())
		if err != nil || got != base {
			t.Fatalf("SetFieldMask(Omitted, absent) = (%v, %v), want original ctx", got, err)
		}

		withOther := metadata.NewOutgoingContext(base, metadata.Pairs("x-trace", "1"))
		got2, err := SetFieldMask(withOther, fields.Omitted())
		if err != nil || got2 != withOther {
			t.Fatalf("SetFieldMask(Omitted, other key) = (%v, %v), want original ctx", got2, err)
		}

		parentMD := metadata.Pairs(MetadataKeyFieldMask, "title", "x-trace", "1")
		parent := metadata.NewOutgoingContext(base, parentMD)
		cleared, err := SetFieldMask(parent, fields.Omitted())
		if err != nil {
			t.Fatalf("SetFieldMask(Omitted, present) error = %v", err)
		}
		clearedMD, ok := metadata.FromOutgoingContext(cleared)
		if !ok || len(clearedMD.Get(MetadataKeyFieldMask)) != 0 || clearedMD.Get("x-trace")[0] != "1" {
			t.Fatalf("clearedMD = %v", clearedMD)
		}
		if parentMD.Get(MetadataKeyFieldMask)[0] != "title" {
			t.Fatalf("parent metadata was mutated: %v", parentMD)
		}
	})

	t.Run("sets_paths_wildcard_empty_and_custom_key_preserving_existing_md", func(t *testing.T) {
		parentMD := metadata.Pairs("x-auth", "tok", MetadataKeyFieldMask, "old")
		parent := metadata.NewOutgoingContext(t.Context(), parentMD)

		cases := []struct {
			name string
			mask fields.Mask
			opts []SetFieldMaskOptions
			key  string
			want string
		}{
			{"paths", fields.MustParse("title,author.name"), nil, MetadataKeyFieldMask, "title,author.name"},
			{"wildcard", fields.Wildcard(), nil, MetadataKeyFieldMask, "*"},
			{"empty", fields.Empty(), nil, MetadataKeyFieldMask, ""},
			{"custom_key", fields.MustParse("name"), []SetFieldMaskOptions{{MetadataKey: "X-Custom-Mask"}}, "x-custom-mask", "name"},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				out, err := SetFieldMask(parent, tc.mask, tc.opts...)
				if err != nil {
					t.Fatalf("SetFieldMask() error = %v", err)
				}
				md, ok := metadata.FromOutgoingContext(out)
				if !ok {
					t.Fatalf("missing outgoing metadata")
				}
				if diff := cmp.Diff([]string{tc.want}, md.Get(tc.key)); diff != "" {
					t.Errorf("md[%q] mismatch (-want +got):\n%s", tc.key, diff)
				}
				if diff := cmp.Diff([]string{"tok"}, md.Get("x-auth")); diff != "" {
					t.Errorf("existing key mutated (-want +got):\n%s", diff)
				}
				if parentMD.Get(MetadataKeyFieldMask)[0] != "old" {
					t.Errorf("parent metadata mutated: %v", parentMD)
				}
			})
		}
	})
}

func TestAcceptLanguagesAndRequestLocale(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")
	de := codes.MustParseLanguage("de")
	langCmp := cmp.Comparer(func(a, b codes.Language) bool { return a == b })

	var nilCtx context.Context
	if _, err := AcceptLanguages(nilCtx); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("AcceptLanguages(nil) error = %v, want %v", err, ErrInvalidOption)
	}
	if _, _, err := RequestLocale(nilCtx, []codes.Language{enUS}, enUS); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("RequestLocale(nil) error = %v, want %v", err, ErrInvalidOption)
	}
	for _, opts := range [][]LocaleOptions{
		{{ErrorDomain: "bad domain"}},
		{{MaxLength: -1}},
		{{MaxItems: -1}},
		{{}, {}},
	} {
		if _, err := AcceptLanguages(t.Context(), opts...); !errors.Is(err, ErrInvalidOption) {
			t.Fatalf("AcceptLanguages(%+v) error = %v, want %v", opts, err, ErrInvalidOption)
		}
	}
	if _, _, err := RequestLocale(t.Context(), []codes.Language{enUS}, enUS, LocaleOptions{}, LocaleOptions{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("RequestLocale(multiple opts) error = %v, want %v", err, ErrInvalidOption)
	}

	if prefs, err := AcceptLanguages(t.Context(), LocaleOptions{}); err != nil || prefs != nil {
		t.Fatalf("AcceptLanguages(no md) = (%v, %v), want (nil, nil)", prefs, err)
	}
	if prefs, err := AcceptLanguages(metadata.NewIncomingContext(t.Context(), metadata.Pairs("other", "x"))); err != nil || prefs != nil {
		t.Fatalf("AcceptLanguages(absent key) = (%v, %v), want (nil, nil)", prefs, err)
	}

	multiCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(
		MetadataKeyAcceptLanguage, "de;q=0.4",
		MetadataKeyAcceptLanguage, "fr;q=0.9",
	))
	prefs, err := AcceptLanguages(multiCtx)
	if err != nil {
		t.Fatalf("AcceptLanguages(multi) error = %v", err)
	}
	wantPrefs := []codes.LanguagePreference{
		{Language: codes.MustParseLanguage("fr"), Quality: 0.9},
		{Language: de, Quality: 0.4},
	}
	if diff := cmp.Diff(wantPrefs, prefs, langCmp); diff != "" {
		t.Fatalf("AcceptLanguages(multi) mismatch (-want +got):\n%s", diff)
	}

	lang, matched, err := RequestLocale(multiCtx, []codes.Language{enUS, frFR}, enUS)
	if err != nil || !matched || lang != frFR {
		t.Fatalf("RequestLocale() = (%v, %v, %v), want (%v, true, nil)", lang, matched, err, frFR)
	}

	_, err = AcceptLanguages(multiCtx, LocaleOptions{MaxLength: 10, ErrorDomain: "api.example.com"})
	if !errors.Is(err, codes.ErrAcceptLanguageTooLong) {
		t.Fatalf("multi-value too long error = %v, want %v", err, codes.ErrAcceptLanguageTooLong)
	}
	info, _ := aipstatus.DetailAs[aipstatus.ErrorInfo](err)
	if info.Reason != codes.ReasonAcceptLanguageTooLong || info.Domain != "api.example.com" || info.Metadata["max_length"] != "10" {
		t.Errorf("ErrorInfo = %+v", info)
	}
	br, ok := aipstatus.DetailAs[aipstatus.BadRequest](err)
	if !ok || len(br.FieldViolations) != 1 || br.FieldViolations[0].Field != MetadataKeyAcceptLanguage {
		t.Errorf("BadRequest = %+v", br)
	}

	prefs, err = AcceptLanguages(multiCtx, LocaleOptions{MaxLength: 18})
	if err != nil || len(prefs) != 2 {
		t.Fatalf("exact boundary AcceptLanguages() = (%v, %v)", prefs, err)
	}

	ignoreCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "bad_tag, fr-FR;q=0.7"))
	gotIgnore, err := AcceptLanguages(ignoreCtx, LocaleOptions{IgnoreInvalid: true})
	if err != nil || len(gotIgnore) != 1 || gotIgnore[0].Language != frFR {
		t.Fatalf("AcceptLanguages(ignore) = (%v, %v)", gotIgnore, err)
	}

	badCtx := metadata.NewIncomingContext(t.Context(), metadata.Pairs(MetadataKeyAcceptLanguage, "bad_tag"))
	if _, _, err := RequestLocale(badCtx, []codes.Language{enUS}, enUS); !errors.Is(err, codes.ErrInvalidAcceptLanguage) {
		t.Fatalf("RequestLocale(invalid) = %v, want %v", err, codes.ErrInvalidAcceptLanguage)
	}

	fallbackLang, matched, err := RequestLocale(t.Context(), []codes.Language{enUS, frFR}, enUS)
	if err != nil || matched || fallbackLang != enUS {
		t.Fatalf("RequestLocale(no md) = (%v, %v, %v), want (%v, false, nil)", fallbackLang, matched, err, enUS)
	}
}

func TestSetAcceptLanguage(t *testing.T) {
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	var nilCtx context.Context
	if _, err := SetAcceptLanguage(nilCtx, frFR); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("SetAcceptLanguage(nil) error = %v, want %v", err, ErrInvalidOption)
	}
	if _, err := SetAcceptLanguage(t.Context(), frFR, codes.Language{}); !errors.Is(err, ErrInvalidOption) {
		t.Fatalf("SetAcceptLanguage(zero) error = %v, want %v", err, ErrInvalidOption)
	}

	t.Run("empty_is_noop_when_absent_and_deletes_without_mutating_parent", func(t *testing.T) {
		base := t.Context()
		got, err := SetAcceptLanguage(base)
		if err != nil || got != base {
			t.Fatalf("SetAcceptLanguage(empty, absent) = (%v, %v), want original ctx", got, err)
		}

		withOther := metadata.NewOutgoingContext(base, metadata.Pairs("x-trace", "1"))
		got2, err := SetAcceptLanguage(withOther)
		if err != nil || got2 != withOther {
			t.Fatalf("SetAcceptLanguage(empty, other key) = (%v, %v), want original ctx", got2, err)
		}

		parentMD := metadata.Pairs(MetadataKeyAcceptLanguage, "en-US", "x-trace", "1")
		parent := metadata.NewOutgoingContext(base, parentMD)
		cleared, err := SetAcceptLanguage(parent)
		if err != nil {
			t.Fatalf("SetAcceptLanguage(empty, present) error = %v", err)
		}
		clearedMD, ok := metadata.FromOutgoingContext(cleared)
		if !ok || len(clearedMD.Get(MetadataKeyAcceptLanguage)) != 0 || clearedMD.Get("x-trace")[0] != "1" {
			t.Fatalf("clearedMD = %v", clearedMD)
		}
		if parentMD.Get(MetadataKeyAcceptLanguage)[0] != "en-US" {
			t.Fatalf("parent metadata mutated: %v", parentMD)
		}
	})

	t.Run("sets_single_and_multi_preserving_existing_md", func(t *testing.T) {
		parentMD := metadata.Pairs("x-auth", "tok")
		parent := metadata.NewOutgoingContext(t.Context(), parentMD)

		singleCtx, err := SetAcceptLanguage(parent, frFR)
		if err != nil {
			t.Fatalf("SetAcceptLanguage(single) error = %v", err)
		}
		md, _ := metadata.FromOutgoingContext(singleCtx)
		if diff := cmp.Diff([]string{"fr-FR"}, md.Get(MetadataKeyAcceptLanguage)); diff != "" {
			t.Errorf("single mismatch (-want +got):\n%s", diff)
		}

		multiCtx, err := SetAcceptLanguage(singleCtx, frFR, enUS)
		if err != nil {
			t.Fatalf("SetAcceptLanguage(multi) error = %v", err)
		}
		md2, _ := metadata.FromOutgoingContext(multiCtx)
		if diff := cmp.Diff([]string{"fr-FR, en-US"}, md2.Get(MetadataKeyAcceptLanguage)); diff != "" {
			t.Errorf("multi mismatch (-want +got):\n%s", diff)
		}
		if diff := cmp.Diff([]string{"tok"}, md2.Get("x-auth")); diff != "" {
			t.Errorf("existing key mismatch (-want +got):\n%s", diff)
		}
		if len(parentMD.Get(MetadataKeyAcceptLanguage)) != 0 {
			t.Errorf("parent metadata mutated: %v", parentMD)
		}
	})
}

func BenchmarkExtractFieldMask(b *testing.B) {
	ctx := metadata.NewIncomingContext(context.Background(), metadata.Pairs(
		MetadataKeyFieldMask, "name,title,author.given_name,author.family_name",
	))
	b.ReportAllocs()
	for b.Loop() {
		mask, err := ExtractFieldMask(ctx)
		if err != nil || mask.IsOmitted() {
			b.Fatalf("ExtractFieldMask() = (%v, %v)", mask, err)
		}
	}
}

func BenchmarkSetFieldMask(b *testing.B) {
	base := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("x-trace", "1"))
	mask := fields.MustParse("name,title,author.given_name")

	b.Run("set", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ctx, err := SetFieldMask(base, mask)
			if err != nil || ctx == nil {
				b.Fatalf("SetFieldMask() = (%v, %v)", ctx, err)
			}
		}
	})

	b.Run("omitted_noop", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ctx, err := SetFieldMask(base, fields.Omitted())
			if err != nil || ctx != base {
				b.Fatalf("SetFieldMask(Omitted) = (%v, %v)", ctx, err)
			}
		}
	})
}

func BenchmarkSetAcceptLanguage(b *testing.B) {
	base := metadata.NewOutgoingContext(context.Background(), metadata.Pairs("x-trace", "1"))
	frFR := codes.MustParseLanguage("fr-FR")
	enUS := codes.MustParseLanguage("en-US")

	b.Run("multi", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ctx, err := SetAcceptLanguage(base, frFR, enUS)
			if err != nil || ctx == nil {
				b.Fatalf("SetAcceptLanguage() = (%v, %v)", ctx, err)
			}
		}
	})

	b.Run("empty_noop", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			ctx, err := SetAcceptLanguage(base)
			if err != nil || ctx != base {
				b.Fatalf("SetAcceptLanguage(empty) = (%v, %v)", ctx, err)
			}
		}
	})
}

func TestTrimOWS(t *testing.T) {
	if got := trimOWS(" \t hello \t "); got != "hello" {
		t.Fatalf("trimOWS() = %q, want hello", got)
	}
	if got := trimOWS(strings.Repeat(" ", 4)); got != "" {
		t.Fatalf("trimOWS(spaces) = %q, want empty", got)
	}
}
