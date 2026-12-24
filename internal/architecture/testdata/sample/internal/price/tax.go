package price

const rate = 12

func withTax(sum int) int {
	return sum + sum*rate/100
}
