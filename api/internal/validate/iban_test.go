package validate

import "testing"

func TestIBAN(t *testing.T) {
	ok := []string{"AT61 1904 3002 3457 3201", "AT611904300234573201", "at611904300234573201", "DE89 3704 0044 0532 0130 00"}
	for _, s := range ok {
		if !IBAN(s) {
			t.Errorf("%q should be valid", s)
		}
	}
	bad := []string{"", "AT61", "AT62 1904 3002 3457 3201", "AT61 1904 3002 3457 320", "FR1420041010050500013M02606", "AT61 1904 3002 3457 32O1", "DE89 3704 0044 0532 0130 01"}
	for _, s := range bad {
		if IBAN(s) {
			t.Errorf("%q should be invalid", s)
		}
	}
}
