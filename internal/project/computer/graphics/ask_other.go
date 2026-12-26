//go:build !darwin

package graphics

import "context"

// ask starts the program that comes with NVIDIA's driver. Without it there is
// nothing to tell, which is no trouble.
func ask(ctx context.Context) []Card {
	return fromNvidia(output(ctx, "nvidia-smi",
		"--query-gpu=name,temperature.gpu,utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits"))
}
