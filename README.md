# MiniChat

面向比赛现场的轻量局域网文字与文件交换工具。主机运行一个 Windows EXE，队友只需使用浏览器。服务不依赖互联网，不使用 UDP 广播、WebRTC、云端中转或反向连接。

## 网络结构

- 主机内置 Wi-Fi：连接主办方网络，仅用于答题与提交。
- 主机 USB 千兆网卡：连接团队交换机，固定为 `10.66.0.1/24`。
- 队友电脑有线网卡：连接同一交换机，依次使用 `10.66.0.2/24`、`10.66.0.3/24` 等地址。
- 团队网卡不设置默认网关和 DNS；MiniChat 只监听 `10.66.0.1:8080`。

这套配置不会把队友流量转发到主办方网络。脚本不会启用 ICS、NAT、网络桥或 IP 转发；检测到相关配置、Wi-Fi/虚拟网卡或现有默认网关时会拒绝执行。使用前仍应确认比赛规则允许自建团队局域网。

## 使用

从 GitHub Actions 下载 `MiniChat-windows-amd64.zip` 并提前解压到每台电脑。

主机以管理员身份打开 PowerShell：

```powershell
Get-NetAdapter -Physical
Set-ExecutionPolicy -Scope Process Bypass
.\scripts\Start-Host.ps1 -AdapterName "以太网 2"
```

`Start-Host.ps1` 会备份并配置指定网卡、添加仅限团队子网的 TCP 8080 入站规则，然后启动 MiniChat。正常关闭程序后会恢复该网卡；如果电脑断电或脚本异常终止，按屏幕显示的备份路径手动恢复。

每台队友电脑以管理员身份运行，地址不能重复：

```powershell
Set-ExecutionPolicy -Scope Process Bypass
.\scripts\Configure-Network.ps1 -Role Client -AdapterName "以太网" -Address 10.66.0.2
```

随后浏览器访问 <http://10.66.0.1:8080>。其他电脑依次改为 `.3`、`.4`。

客户端比赛结束后恢复网卡：

```powershell
.\scripts\Restore-Network.ps1 -BackupPath ".\data\network-backups\client-12-20260829-120000.json"
```

请使用配置脚本实际输出的备份文件名。拔掉专用 USB 网卡也会立即移除它的活动路由，但再次把该网卡用于正常上网前仍应恢复配置。

## 功能与边界

- 实时文字消息，支持换行和最高 1 MiB 的长文本；内容按原文保存。
- 一键复制文本；在局域网 HTTP 页面中自动使用兼容的剪贴板回退方案。
- 文件上传、下载、进度显示和 SHA-256 校验值；默认单文件上限 512 MiB。
- 消息保存在 `data/messages.jsonl`，文件保存在 `data/uploads`，重启后仍可查看。
- 浏览器通过同一个 TCP 端口使用 HTTP 与 SSE，不依赖组播，因此不会再出现“本机通、两台电脑不通”的 UDP 发现问题。
- 当前没有账号体系。它依靠物理隔离的团队交换机和只绑定专用网卡来限制访问，不应以 `0.0.0.0` 监听比赛方网络。

## 本地开发

需要 Go 1.22 或更高版本：

```powershell
go test ./...
go build -trimpath -o MiniChat.exe .
```

无需专用网卡的本机测试：

```powershell
.\MiniChat.exe -listen 127.0.0.1:8080 -data .\test-data
```

项目仅使用 Go 标准库。发布后的队友电脑无需安装 Go 或任何运行库。
