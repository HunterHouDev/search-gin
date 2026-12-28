//go:build !windows

package service

import "fmt"

// SetAutoStart 非 Windows 平台不支持注册表开机启动
func SetAutoStart(enable bool) error {
	return fmt.Errorf("开机启动功能仅支持 Windows")
}

// IsAutoStart 非 Windows 平台恒为未启用
func IsAutoStart() (bool, error) {
	return false, nil
}
