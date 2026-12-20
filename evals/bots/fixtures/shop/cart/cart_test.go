package cart

import "testing"

func TestAddMerges(t *testing.T) {
	var c Cart
	c.Add(Item{SKU: "tea", Cents: 450, Qty: 1})
	c.Add(Item{SKU: "tea", Cents: 450, Qty: 2})
	if len(c.Items) != 1 || c.Items[0].Qty != 3 {
		t.Fatalf("items %+v", c.Items)
	}
	if c.Total() != 1350 {
		t.Errorf("total %d", c.Total())
	}
}

func TestRemove(t *testing.T) {
	c := Cart{Items: []Item{{SKU: "tea", Qty: 1}, {SKU: "mug", Qty: 1}}}
	c.Remove("tea")
	if len(c.Items) != 1 || c.Items[0].SKU != "mug" {
		t.Errorf("items %+v", c.Items)
	}
}
