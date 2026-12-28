//go:build windows

package service

import (
	"fmt"

	"golang.org/x/sys/windows/registry"
)

const (
	autoStartKey  = `Software\Microsoft\Windows\CurrentVersion\Run`
	autoStartName = "SearchGin"
)

// SetAutoStart 启用/移除当前用户的开机启动项（指向 appstart.exe）
func SetAutoStart(enable bool) error {
	key, err := registry.OpenKey(registry.CURRENT_USER, autoStartKey, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("打开开机启动注册表项失败: %w", err)
	}
	defer key.Close()

	if !enable {
		if err := key.DeleteValue(autoStartName); err != nil && err != registry.ErrNotExist {
			return fmt.Errorf("移除开机启动项失败: %w", err)
		}
		return nil
	}
	exe := AppStartExePath()
	if exe == "" {
		return fmt.Errorf("无法确定 appstart.exe 路径")
	}
	// 路径带引号，兼容包含空格的目录
	if err := key.SetStringValue(autoStartName, `"`+exe+`"`); err != nil {
		return fmt.Errorf("写入开机启动项失败: %w", err)
	}
	return nil
}

// IsAutoStart 查询当前用户是否已配置开机启动
func IsAutoStart() (bool, error) {
	key, err := registry.OpenKey(registry.CURRENT_USER, autoStartKey, registry.QUERY_VALUE)
	if err == registry.ErrNotExist {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("读取开机启动注册表项失败: %w", err)
	}
	defer key.Close()
	_, _, err = key.GetStringValue(autoStartName)
	if err == registry.ErrNotExist {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}
