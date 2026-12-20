// Package price works out what an order costs. All amounts are in cents.
package price

// Discount returns cents with percent taken off.
func Discount(cents int64, percent int) int64 {
	return cents - cents*int64(percent)/100
}

// FreeShipping says whether an order ships free: orders of $50.00 or more do.
func FreeShipping(cents int64) bool {
	return cents > 5000
}

// Tax returns the tax on cents at rate basis points (825 = 8.25%), rounded to the nearest cent.
func Tax(cents int64, rate int) int64 {
	return (cents*int64(rate) + 5000) / 10000
}
