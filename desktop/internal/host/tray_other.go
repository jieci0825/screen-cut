//go:build !darwin

package host

// setDefaultTrayPosition 在其他平台保留系统默认的托盘排序。
func setDefaultTrayPosition() {}
