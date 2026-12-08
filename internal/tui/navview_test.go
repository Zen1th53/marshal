package tui

func runeKey(r rune) KeyEvent { return KeyEvent{Type: KeyRune, Rune: r} }
