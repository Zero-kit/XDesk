//go:build !windows && !(darwin && cgo)

package hostagent

import "fmt"

func MatchDisplayResolution(_ uint32, _, _ int) (int, int, error) {
	return 0, 0, fmt.Errorf("当前系统暂不支持远程自动切换物理屏分辨率（Windows / macOS 被控端原生支持）")
}

func RestoreDisplayResolutions() (bool, error) {
	return false, nil
}
