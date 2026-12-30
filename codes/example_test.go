package codes_test

import (
	"context"
	"fmt"

	"github.com/AndreiCocan/golang-aip/codes"
)

func Example() {
	// Parse and canonicalize standard region, currency, and BCP-47 language codes.
	region, err := codes.ParseRegion("us")
	if err != nil {
		panic(err)
	}
	currency, err := codes.ParseCurrency("usd")
	if err != nil {
		panic(err)
	}
	lang, err := codes.ParseLanguage("en-Latn-us")
	if err != nil {
		panic(err)
	}
	fmt.Println(region, currency, lang)
	// Output:
	// US USD en-US
}

func ExampleParseRegion() {
	// Normalize legacy aliases ("uk" -> "GB") and restrict inputs to sovereign countries.
	r, err := codes.ParseRegion("uk", codes.RegionOptions{CountriesOnly: true})
	if err != nil {
		panic(err)
	}
	fmt.Println(r.String(), r.IsCountry())
	// Output:
	// GB true
}

func ExampleParseCurrency() {
	// Restrict accepted currencies to a service allowlist.
	c, err := codes.ParseCurrency("usd", codes.CurrencyOptions{Allowed: []string{"USD", "EUR"}})
	if err != nil {
		panic(err)
	}
	fmt.Println(c.String())
	// Output:
	// USD
}

func ExampleParseLanguage() {
	// Canonicalize a BCP-47 tag and inspect its base language and region subtags.
	l, err := codes.ParseLanguage("en-Latn-gb")
	if err != nil {
		panic(err)
	}
	fmt.Println(l.String(), l.Base(), l.Region())
	// Output:
	// en-GB en GB
}

func ExampleParseMediaType() {
	// Parse MIME media types, normalize parameters, and enforce an allowlist.
	mt, err := codes.ParseMediaType("TEXT/PLAIN; CHARSET=utf-8", codes.MediaTypeOptions{Allowed: []string{"text/plain"}})
	if err != nil {
		panic(err)
	}
	charset, _ := mt.Param("charset")
	fmt.Println(mt.Essence(), charset)
	// Output:
	// text/plain utf-8
}

func ExampleParseTimeZone() {
	// Validate IANA time zone identifiers.
	tz, err := codes.ParseTimeZone("UTC")
	if err != nil {
		panic(err)
	}
	fmt.Println(tz.String())
	// Output:
	// UTC
}

func ExampleParseUTCOffset() {
	// Normalize fixed UTC offsets to +/-HH:MM and inspect the offset in seconds.
	off, err := codes.ParseUTCOffset("+0530")
	if err != nil {
		panic(err)
	}
	fmt.Println(off.String(), off.Seconds())
	// Output:
	// +05:30 19800
}

func ExampleParseAcceptLanguage() {
	// Parse Accept-Language headers sorted by descending quality weight.
	prefs, err := codes.ParseAcceptLanguage("en-US;q=0.8, fr-FR;q=0.9")
	if err != nil {
		panic(err)
	}
	fmt.Println(prefs[0].Language, prefs[0].Quality, prefs[1].Language, prefs[1].Quality)
	// Output:
	// fr-FR 0.9 en-US 0.8
}

func ExampleNegotiateLanguage() {
	// Pick the best supported language for a client's preferences with a fallback default.
	prefs, err := codes.ParseAcceptLanguage("fr;q=0.9, en;q=0.5")
	if err != nil {
		panic(err)
	}
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	lang, matched := codes.NegotiateLanguage(prefs, []codes.Language{enUS, frFR}, enUS)
	fmt.Println(lang, matched)
	// Output:
	// fr-FR true
}

func ExampleLanguageFromContext() {
	// Store and retrieve the negotiated request language through context.
	ctx := codes.WithLanguage(context.Background(), codes.MustParseLanguage("fr-FR"))
	lang, ok := codes.LanguageFromContext(ctx)
	fmt.Println(ok, lang)
	// Output:
	// true fr-FR
}

func Example_workflow() {
	// Negotiate a storefront locale and validate pricing region and currency for a book catalog.
	enUS := codes.MustParseLanguage("en-US")
	frFR := codes.MustParseLanguage("fr-FR")

	prefs, err := codes.ParseAcceptLanguage("fr-FR;q=0.9, en;q=0.5")
	if err != nil {
		panic(err)
	}
	lang, _ := codes.NegotiateLanguage(prefs, []codes.Language{enUS, frFR}, enUS)
	ctx := codes.WithLanguage(context.Background(), lang)

	region, err := codes.ParseRegion("fr", codes.RegionOptions{CountriesOnly: true})
	if err != nil {
		panic(err)
	}
	currency, err := codes.ParseCurrency("eur", codes.CurrencyOptions{Allowed: []string{"USD", "EUR"}})
	if err != nil {
		panic(err)
	}

	resolvedLang, _ := codes.LanguageFromContext(ctx)
	fmt.Println(resolvedLang, region, currency)
	// Output:
	// fr-FR FR EUR
}
