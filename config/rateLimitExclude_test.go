package config_test

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/pilinux/gorest/config"
)

type rateLimitExcludeTest struct {
	name    string
	raw     string
	want    []netip.Prefix
	wantErr string // substring of the error; empty means no error
}

func TestParseRateLimitExclude(t *testing.T) {
	mp := netip.MustParsePrefix
	tests := []rateLimitExcludeTest{
		{name: "empty", raw: "", want: nil},
		{name: "only spaces and commas", raw: " , ,, ", want: nil},
		{name: "single IPv4", raw: "203.0.113.7", want: []netip.Prefix{mp("203.0.113.7/32")}},
		{name: "single IPv6", raw: "2001:db8::1", want: []netip.Prefix{mp("2001:db8::1/128")}},
		{name: "IPv4 CIDR", raw: "10.0.0.0/8", want: []netip.Prefix{mp("10.0.0.0/8")}},
		{name: "IPv6 CIDR", raw: "2001:db8::/32", want: []netip.Prefix{mp("2001:db8::/32")}},
		{name: "CIDR with host bits is masked", raw: "10.1.2.3/8", want: []netip.Prefix{mp("10.0.0.0/8")}},
		{
			name: "mixed list with spaces and empty items",
			raw:  " 10.0.0.0/8, 203.0.113.7 ,, 2001:db8::/32,",
			want: []netip.Prefix{mp("10.0.0.0/8"), mp("203.0.113.7/32"), mp("2001:db8::/32")},
		},
		{name: "IPv4-mapped IPv6 address is unmapped", raw: "::ffff:192.0.2.1", want: []netip.Prefix{mp("192.0.2.1/32")}},
		{name: "IPv4-mapped IPv6 prefix is unmapped", raw: "::ffff:10.0.0.0/104", want: []netip.Prefix{mp("10.0.0.0/8")}},
		{name: "zone is dropped", raw: "fe80::1%eth0", want: []netip.Prefix{mp("fe80::1/128")}},
		{name: "invalid entry", raw: "10.0.0.0/8, not-an-ip", wantErr: `"not-an-ip"`},
		{name: "invalid CIDR", raw: "10.0.0.0/33", wantErr: `"10.0.0.0/33"`},
		{name: "IPv4-mapped prefix shorter than /96", raw: "::ffff:0:0/80", wantErr: `"::ffff:0:0/80"`},
		{name: "IPv4 /0", raw: "0.0.0.0/0", wantErr: `"0.0.0.0/0"`},
		{name: "IPv6 /0", raw: "203.0.113.7, ::/0", wantErr: `"::/0"`},
		{name: "IPv4-mapped /96 is a /0", raw: "::ffff:0.0.0.0/96", wantErr: "/0"},
	}

	for i := range tests {
		tc := tests[i]
		t.Run(tc.name, func(t *testing.T) {
			got, err := config.ParseRateLimitExclude(tc.raw)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("expected error containing %s, got: %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("expected %v, got %v", tc.want, got)
			}
		})
	}
}
