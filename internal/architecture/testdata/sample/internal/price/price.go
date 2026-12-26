// Package price adds up prices.
package price

// Total adds the prices and the tax.
func Total(prices []int) int {
	sum := 0
	for _, p := range prices {
		sum += p
	}
	return withTax(sum)
}
