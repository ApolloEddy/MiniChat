package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"
)

//go:embed web/*
var embeddedWeb embed.FS

var version = "dev"

func main() {
	defaultData := "data"
	if executable, err := os.Executable(); err == nil {
		defaultData = filepath.Join(filepath.Dir(executable), "data")
	}

	listenAddress := flag.String("listen", "10.66.0.1:8080", "监听地址；应填写团队专用网卡的 IP 和端口")
	dataDirectory := flag.String("data", defaultData, "消息和文件保存目录")
	maxUploadMiB := flag.Int64("max-upload", 512, "单个文件大小上限（MiB）")
	openBrowser := flag.Bool("open", true, "启动后打开浏览器")
	showVersion := flag.Bool("version", false, "显示版本")
	flag.Parse()

	if *showVersion {
		fmt.Println(version)
		return
	}
	if *maxUploadMiB < 1 || *maxUploadMiB > 4096 {
		log.Fatal("max-upload 必须在 1 到 4096 MiB 之间")
	}

	webRoot, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		log.Fatalf("加载网页资源失败：%v", err)
	}
	chat, err := NewChatServer(*dataDirectory, *maxUploadMiB*1024*1024, 5000)
	if err != nil {
		log.Fatalf("初始化失败：%v", err)
	}

	listener, err := net.Listen("tcp", *listenAddress)
	if err != nil {
		log.Fatalf("无法监听 %s：%v\n请先配置专用网卡，或用 -listen 指定该网卡的地址。", *listenAddress, err)
	}

	httpServer := &http.Server{
		Handler:           chat.Handler(webRoot),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
	}

	url := "http://" + listener.Addr().String()
	log.Printf("MiniChat %s 已启动：%s", version, url)
	log.Printf("数据目录：%s", *dataDirectory)
	if host, _, splitErr := net.SplitHostPort(listener.Addr().String()); splitErr == nil && (host == "0.0.0.0" || host == "::" || host == "") {
		log.Printf("警告：当前监听所有网卡。比赛环境请绑定团队专用网卡地址，避免向主办方网络暴露服务。")
	}

	if *openBrowser {
		go func() {
			time.Sleep(350 * time.Millisecond)
			if err := launchBrowser(url); err != nil {
				log.Printf("未能自动打开浏览器，请手动访问 %s", url)
			}
		}()
	}

	go func() {
		if err := httpServer.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Fatalf("服务异常退出：%v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	shutdownDeadline := time.Now().Add(5 * time.Second)
	if err := httpServer.Close(); err != nil && time.Now().Before(shutdownDeadline) {
		log.Printf("关闭服务时发生错误：%v", err)
	}
}

func launchBrowser(url string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		command = exec.Command("open", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	return command.Start()
}
