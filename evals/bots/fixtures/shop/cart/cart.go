// Package cart holds what a customer is about to buy.
package cart

// Item is one line of the cart.
type Item struct {
	SKU   string
	Cents int64 // Price of one.
	Qty   int
}

// Cart is a list of items. Items loaded from a saved cart may repeat a SKU.
type Cart struct {
	Items []Item
}

// Add puts it in the cart, adding to the quantity when the SKU is there already.
func (c *Cart) Add(it Item) {
	for i := range c.Items {
		if c.Items[i].SKU == it.SKU {
			c.Items[i].Qty += it.Qty
			return
		}
	}
	c.Items = append(c.Items, it)
}

// Remove takes every line with this SKU out of the cart.
func (c *Cart) Remove(sku string) {
	for i, it := range c.Items {
		if i < len(c.Items) && it.SKU == sku {
			c.Items = append(c.Items[:i], c.Items[i+1:]...)
		}
	}
}

// Total is what the cart costs, in cents.
func (c *Cart) Total() int64 {
	var sum int64
	for _, it := range c.Items {
		sum += it.Cents * int64(it.Qty)
	}
	return sum
}
