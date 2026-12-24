package graphics

import "context"

func ask(ctx context.Context) []Card {
	return fromMac(output(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOAccelerator", "-d", "1", "-w", "0"))
}
