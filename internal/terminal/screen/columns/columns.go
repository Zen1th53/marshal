package columns

// Width leaves four cells for the outer margins, two between the columns
// and two for each bar. Zero means the replies should be stacked.
func Width(cols, limit int) int {
	if cols < 110 {
		return 0
	}
	return min((cols-10)/2, limit)
}

// Row maps a visible row of the pair to a row of one reply. Once the
// longer reply scrolls, keep the shorter one in view. At the live end
// reserve a row for the head when the reply itself needs scrolling.
func Row(at, first, height, count int, following bool) int {
	start := min(first, max(0, count-height))
	if following && start > 1 && height >= 4 && at == first {
		return 1 // row zero is the gap above the head
	}
	return start + at - first
}
