package price

import "testing"

func TestDiscount(t *testing.T) {
	if got := Discount(1000, 10); got != 900 {
		t.Errorf("Discount(1000, 10) = %d, want 900", got)
	}
}

func TestFreeShipping(t *testing.T) {
	if !FreeShipping(6000) {
		t.Error("6000 should ship free")
	}
	if FreeShipping(100) {
		t.Error("100 should not ship free")
	}
}
