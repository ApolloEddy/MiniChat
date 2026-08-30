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
	"strings"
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
	adapterOverride := flag.String("adapter", "", "显式指定并在启动时配置团队有线网卡")
	manageNetwork := flag.Bool("network", runtime.GOOS == "windows", "提供局域网配置、诊断和恢复功能")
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
			log.Fatal("局域网网络控制仅支持 Windows；其他系统请使用 -network=false")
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
	browserLaunchScheduled := false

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
		log.Printf("本机聊天已就绪：%s（尚未修改网卡）", browserURL)
		if *openBrowser {
			browserLaunchScheduled = true
			go openBrowserWhenReady(browserURL)
		}

		monitorContext, cancel := context.WithCancel(context.Background())
		monitorCancel = cancel
		recoveryReady := true
		if err := networkManager.RecoverPreviousSession(monitorContext); err != nil {
			recoveryReady = false
			log.Printf("恢复上次网卡设置失败：%v", err)
			log.Printf("请在本机控制台 %s 中点击“恢复电脑网络”。", browserURL)
		}
		if err := networkManager.Detect(monitorContext); err != nil {
			log.Printf("有线网卡检测尚未完成：%v", err)
		}

		// Ordinary launches deliberately stay in local-only mode. Supplying
		// -adapter is an explicit command-line opt-in for unattended setup.
		if recoveryReady && strings.TrimSpace(*adapterOverride) != "" {
			if err := networkManager.Configure(monitorContext, *adapterOverride); err != nil {
				log.Printf("指定网卡配置失败：%v", err)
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
		}
		networkManager.StartMonitor(monitorContext)
	} else {
		if err := teamServer.Start(); err != nil {
			log.Fatalf("无法监听 %s：%v", *listenAddress, err)
		}
		if host, _, splitErr := net.SplitHostPort(*listenAddress); splitErr == nil && (host == "0.0.0.0" || host == "::" || host == "") {
			log.Printf("警告：当前监听所有网卡。建议绑定指定的局域网地址。")
		}
		browserURL = "http://" + teamServer.Address()
	}

	log.Printf("MiniChat %s 已启动：%s", version, browserURL)
	log.Printf("数据目录：%s", *dataDirectory)
	if *openBrowser && !browserLaunchScheduled {
		go openBrowserWhenReady(browserURL)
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
		networkWasChanged := networkManager.View().Active
		if err := networkManager.Restore(shutdownContext); err != nil {
			log.Printf("自动恢复网卡失败：%v", err)
			log.Printf("恢复点保留在数据目录中，下次启动会再次尝试恢复。")
		} else if networkWasChanged {
			log.Print("团队网卡已恢复到程序启动前的设置。")
		} else {
			log.Print("电脑网络保持原样。")
		}
	}
	if controlServer != nil {
		_ = controlServer.Stop(shutdownContext)
	}
	close(shutdownComplete)
}

func openBrowserWhenReady(url string) {
	transport := &http.Transport{Proxy: nil}
	client := &http.Client{Transport: transport, Timeout: 250 * time.Millisecond}
	defer transport.CloseIdleConnections()
	readyURL := strings.TrimRight(url, "/") + "/healthz"
	deadline := time.Now().Add(4 * time.Second)
	for {
		response, err := client.Get(readyURL)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err := launchBrowser(url); err != nil {
		log.Printf("未能自动打开浏览器，请手动访问 %s", url)
	}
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
