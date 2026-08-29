package main

import (
	"context"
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
	"sync"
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

	listenAddress := flag.String("listen", "10.66.0.1:8080", "团队局域网监听地址")
	controlAddress := flag.String("control", "127.0.0.1:0", "仅主机可访问的控制台地址；端口 0 表示自动分配")
	dataDirectory := flag.String("data", defaultData, "消息、文件和网络恢复点保存目录")
	adapterOverride := flag.String("adapter", "", "首次启动时指定团队有线网卡名称")
	manageNetwork := flag.Bool("network", runtime.GOOS == "windows", "自动配置并恢复团队网卡")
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
	if *manageNetwork {
		controlHost, _, err := net.SplitHostPort(*controlAddress)
		controlIP := net.ParseIP(controlHost)
		if err != nil || controlIP == nil || !controlIP.IsLoopback() {
			log.Fatal("本机控制台必须绑定数字回环地址，例如 127.0.0.1:0")
		}
	}

	if *manageNetwork {
		if !networkControlSupported() {
			log.Fatal("自动网络控制仅支持 Windows；其他系统请使用 -network=false")
		}
		elevated, err := processIsElevated()
		if err != nil {
			log.Fatalf("检查管理员权限失败：%v", err)
		}
		if !elevated {
			log.Print("正在请求管理员权限，用于配置专用有线网卡……")
			if err := relaunchElevated(); err != nil {
				log.Fatalf("未获得管理员权限：%v", err)
			}
			return
		}
	}

	webRoot, err := fs.Sub(embeddedWeb, "web")
	if err != nil {
		log.Fatalf("加载网页资源失败：%v", err)
	}
	chat, err := NewChatServer(*dataDirectory, *maxUploadMiB*1024*1024, 5000)
	if err != nil {
		log.Fatalf("初始化失败：%v", err)
	}
	chatHandler := chat.Handler(webRoot)
	teamServer := NewManagedHTTPServer(*listenAddress, chatHandler)

	stop := make(chan struct{})
	shutdownComplete := make(chan struct{})
	var stopOnce sync.Once
	requestStop := func() { stopOnce.Do(func() { close(stop) }) }
	unregisterCloseHandler := installCloseHandler(requestStop, shutdownComplete)
	defer unregisterCloseHandler()

	var controlServer *ManagedHTTPServer
	var networkManager *NetworkManager
	var monitorCancel context.CancelFunc
	browserURL := "http://" + *listenAddress

	if *manageNetwork {
		scriptsDirectory := locateScriptsDirectory()
		host, portText, err := net.SplitHostPort(*listenAddress)
		if err != nil {
			log.Fatalf("团队监听地址无效：%v", err)
		}
		port, err := net.LookupPort("tcp", portText)
		if err != nil || net.ParseIP(host) == nil {
			log.Fatal("团队监听地址必须使用数字 IP 和端口，例如 10.66.0.1:8080")
		}
		networkManager, err = NewNetworkManager(*dataDirectory, scriptsDirectory, host, port)
		if err != nil {
			log.Fatalf("初始化网络控制失败：%v", err)
		}

		admin := NewAdminController(networkManager, teamServer, "http://"+*listenAddress, requestStop)
		controlMux := http.NewServeMux()
		controlMux.Handle("/api/admin/", admin.Handler())
		controlMux.Handle("/", chatHandler)
		controlServer = NewManagedHTTPServer(*controlAddress, controlMux)
		if err := controlServer.Start(); err != nil {
			log.Fatalf("启动本机控制台失败：%v", err)
		}
		browserURL = "http://" + controlServer.Address()

		monitorContext, cancel := context.WithCancel(context.Background())
		monitorCancel = cancel
		if err := networkManager.AutoConfigure(monitorContext, *adapterOverride); err != nil {
			log.Printf("自动配置尚未完成：%v", err)
			log.Printf("请在本机控制台 %s 中选择网卡并启用。", browserURL)
		} else if err := teamServer.Start(); err != nil {
			log.Printf("团队服务启动失败：%v", err)
			rollbackContext, cancelRollback := context.WithTimeout(context.Background(), 45*time.Second)
			if restoreErr := networkManager.Restore(rollbackContext); restoreErr != nil {
				log.Printf("团队端口冲突后自动恢复网卡失败：%v", restoreErr)
			} else {
				log.Print("因团队端口不可用，网卡配置已自动回滚。请关闭占用程序或用 -listen 指定其他端口。")
			}
			cancelRollback()
		} else {
			log.Printf("团队局域网已启用：%s", "http://"+*listenAddress)
		}
		networkManager.StartMonitor(monitorContext)
	} else {
		if err := teamServer.Start(); err != nil {
			log.Fatalf("无法监听 %s：%v", *listenAddress, err)
		}
		if host, _, splitErr := net.SplitHostPort(*listenAddress); splitErr == nil && (host == "0.0.0.0" || host == "::" || host == "") {
			log.Printf("警告：当前监听所有网卡。比赛环境请绑定团队专用网卡地址。")
		}
		browserURL = "http://" + teamServer.Address()
	}

	log.Printf("MiniChat %s 已启动：%s", version, browserURL)
	log.Printf("数据目录：%s", *dataDirectory)
	if *openBrowser {
		go func() {
			time.Sleep(350 * time.Millisecond)
			if err := launchBrowser(browserURL); err != nil {
				log.Printf("未能自动打开浏览器，请手动访问 %s", browserURL)
			}
		}()
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	select {
	case <-signals:
	case <-stop:
	}

	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancelShutdown()
	if monitorCancel != nil {
		monitorCancel()
	}
	_ = teamServer.Stop(shutdownContext)
	if networkManager != nil {
		if err := networkManager.Restore(shutdownContext); err != nil {
			log.Printf("自动恢复网卡失败：%v", err)
			log.Printf("恢复点保留在数据目录中，下次启动会再次尝试恢复。")
		} else {
			log.Print("团队网卡已恢复到程序启动前的设置。")
		}
	}
	if controlServer != nil {
		_ = controlServer.Stop(shutdownContext)
	}
	close(shutdownComplete)
}

func locateScriptsDirectory() string {
	if executable, err := os.Executable(); err == nil {
		candidate := filepath.Join(filepath.Dir(executable), "scripts")
		if info, statErr := os.Stat(candidate); statErr == nil && info.IsDir() {
			return candidate
		}
	}
	workingDirectory, _ := os.Getwd()
	return filepath.Join(workingDirectory, "scripts")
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
