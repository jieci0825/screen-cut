package main

import (
	"log"

	"github.com/egoist/mygo"

	"screen-cut/internal/host"
)

// main 注册桌面命令，系统就绪后再装配原生采集和预览服务。
func main() {
	// MyGo 生成 TypeScript 客户端时无需打开窗口或请求权限。
	desktop := &host.Desktop{}
	mygo.Bind(desktop)
	mygo.App.WhenReady(func() {
		if err := host.Initialize(desktop); err != nil {
			log.Fatal(err)
		}

		// 沿用 MyGo 的应用名作为初始窗口标题，开发版自动带 Dev 后缀。
		window := mygo.NewWindow(mygo.WindowOptions{
			Width:           880,
			Height:          720,
			MinWidth:        700,
			MinHeight:       590,
			BackgroundColor: "#f5f6f8",
			URL:             "/",
		})
		host.ProtectClose(desktop, window)
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
