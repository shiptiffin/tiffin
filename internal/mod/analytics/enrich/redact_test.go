package enrich

import "testing"

func TestRedactPath(t *testing.T) {
	for in, want := range map[string]string{
		"/m/8T_GorHXzyWg12KwqMlIwg2kzXtg4yXtCKYMfPzDBSo":    "/m/[private]",
		"/auth/FyeX2VueLZPl6n1Hh9tsQGZ_7LFLRcQynoNpfPc0Bj0": "/auth/[private]",
		"/auth/abcdefghijklmnopqrst":                        "/auth/[private]",
		"/order/bkqxwzjHoC5bxZMKgTJ6N/done":                 "/order/[private]/done",
		"/i/k3j9x0a8b7c6d5e4f3g2":                           "/i/[private]",
		"/sheets/01a2a0ed-3494-7cf0-80f4-a5c984753f51":      "/sheets/[id]",
		"/c/5f2b9c0e8d7a6b5c4d3e2f1a0b9c8d7e":               "/c/[id]",
		"/confirm/ada@example.com":                          "/confirm/[email]",
		// Pages stay pages.
		"/":                                 "/",
		"/manaias-bbq-plate-sale-vp7m/done": "/manaias-bbq-plate-sale-vp7m/done",
		"/practice-test/residential-wireman-2026/":                       "/practice-test/residential-wireman-2026/",
		"/guides/claude-code-screen-recorder-for-mac":                    "/guides/claude-code-screen-recorder-for-mac",
		"/texas/dallas-county/":                                          "/texas/dallas-county/",
		"/parcel/23391/":                                                 "/parcel/23391/",
		"/auth/forgot-password-page":                                     "/auth/forgot-password-page",
		"/docs/HowToMakeAPlanner":                                        "/docs/HowToMakeAPlanner",
		"/verify/MVJX5-4PQTW/":                                           "/verify/MVJX5-4PQTW/",
		"/blog/2026-12-23-what-changed-in-v041":                          "/blog/2026-12-23-what-changed-in-v041",
		"/%D1%81%D1%82%D0%B0%D1%82%D1%8C%D0%B8/%D0%BF%D1%80%D0%B8%D0%B2": "/%D1%81%D1%82%D0%B0%D1%82%D1%8C%D0%B8/%D0%BF%D1%80%D0%B8%D0%B2",
	} {
		if got := RedactPath(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
		if again := RedactPath(want); again != want {
			t.Errorf("%s again: %s", want, again)
		}
	}
}
