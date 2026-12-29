package regions

import (
	"regexp"
	"strings"
	"testing"
)

// countries are the ISO 3166-1 codes of the countries the providers are in.
const countries = " AE AT AU BE BR CA CH CL CN DE DK ES FI FR GB GR HK ID IE IL IN IT JP KR MX MY NL NO NZ PH PL QA SA SE SG TH TW US ZA "

func TestPlaces(t *testing.T) {
	code := regexp.MustCompile(`^[a-z0-9-]{1,64}$`)
	if len(places) != 4 {
		t.Fatalf("%d providers", len(places))
	}
	for provider, regions := range places {
		if len(regions) < 25 {
			t.Errorf("%s: only %d regions", provider, len(regions))
		}
		for region, place := range regions {
			if !code.MatchString(region) || place.City == "" || strings.TrimSpace(place.City) != place.City ||
				len(place.Country) != 2 || !strings.Contains(countries, " "+place.Country+" ") {
				t.Errorf("%s %s: %+v", provider, region, place)
			}
		}
	}
}

func TestLookup(t *testing.T) {
	if got := Lookup("azure", "newzealandnorth"); got == nil || *got != (Place{"Auckland", "NZ"}) {
		t.Fatalf("got %v", got)
	}
	// The same code is another place at another provider.
	if aws, ali := Lookup("aws", "us-west-1"), Lookup("alibaba", "us-west-1"); aws == nil || ali == nil || *aws == *ali {
		t.Fatalf("aws %v, alibaba %v", aws, ali)
	}
	for _, miss := range [][2]string{{"aws", "moon-1"}, {"other", "us-west-1"}, {"", ""}} {
		if got := Lookup(miss[0], miss[1]); got != nil {
			t.Fatalf("%v: %v", miss, got)
		}
	}
}
