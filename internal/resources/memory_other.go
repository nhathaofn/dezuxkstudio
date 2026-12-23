//go:build !windows

package resources

func memoryBudget() int { return 2048 }

func SystemSampler() (func() (int, int, int), func()) {
	return func() (int, int, int) { return 0, 0, 0 }, func() {}
}
