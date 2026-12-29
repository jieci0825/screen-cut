package main

import (
	"log"

	"github.com/egoist/mygo"

	"screen-cut/internal/host"
)

// main 只启动菜单栏服务，录制面板、偏好设置和剪辑窗口按需创建。
func main() {
	// 无窗口时仍保留菜单栏入口，只有应用退出命令会结束宿主。
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})
	desktop := &host.Desktop{}
	mygo.Bind(desktop)
	mygo.App.WhenReady(func() {
		if err := host.Initialize(desktop); err != nil {
			log.Fatal(err)
		}
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
