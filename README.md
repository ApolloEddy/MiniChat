<div align="center">

# MiniChat

**轻量、免安装的局域网聊天与文件交换工具**

[下载 Windows 版](https://github.com/ApolloEddy/MiniChat/releases/latest) · [使用说明](#快速开始) · [开源许可](LICENSE)

</div>

MiniChat 由一个 Windows 程序和浏览器界面组成。运行程序后，同一局域网中的其他电脑可以加入聊天，发送文字、长文本和文件，无需账号或互联网。

![MiniChat 聊天界面](docs/images/chat-guide.jpg)

## 主要功能

| 群聊 | 文件交换 | 安全切换 |
| :---: | :---: | :---: |
| 多台电脑实时收发消息 | 上传、下载与 SHA-256 校验 | 按需建立局域网，一键恢复电脑网络 |

## 连接方式

```mermaid
flowchart LR
    H[运行 MiniChat 的电脑] --- S[交换机]
    S --- A[电脑 A]
    S --- B[电脑 B]
    S --- C[更多电脑]
```

推荐让运行 MiniChat 的电脑通过 USB 有线网卡连接交换机，其他电脑也用网线接入同一交换机。

## 快速开始

### 1. 启动 MiniChat

从 [Releases](https://github.com/ApolloEddy/MiniChat/releases/latest) 下载 Windows ZIP，完整解压后双击 `MiniChat.exe`。

首次启动会请求管理员权限，然后直接打开本机聊天页面。此时电脑网络不会被修改，即使只有一台电脑、没有连接交换机，也可以正常发送消息进行体验。

需要让其他电脑加入时，点击右上角的“局域网”，选择接入交换机的有线网卡，再点击“建立局域网”。

### 2. 连接其他电脑

在其他电脑上以管理员身份打开 PowerShell，在 MiniChat 解压目录中运行：

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\Configure-Network.ps1 -Role Client -AdapterName "以太网" -Address 10.66.0.2
```

每台电脑的地址不能重复，依次使用 `10.66.0.2`、`10.66.0.3`、`10.66.0.4`……

配置完成后，浏览器打开：

<http://10.66.0.1:8080>

### 3. 聊天与传文件

- 输入昵称和消息，按 Enter 或点击“发送”；
- 点击“文件”选择要共享的文件；
- 点击消息右上角的 `···`，可按需查看精确时间、UID、MID 和来源 IP；
- 点击文件名下载，点击“复制哈希”复制 SHA-256。

## 局域网设置

| 操作 | 作用 |
| --- | --- |
| **建立局域网** | 保存当前设置，然后为所选有线网卡建立专用局域网 |
| **恢复电脑网络** | 停止其他电脑的连接，并还原建立局域网前的设置 |
| **修复连接** | 已建立局域网但连接异常时重新检查 |
| **退出 MiniChat** | 恢复电脑网络后关闭程序 |

程序不会给专用网卡添加默认网关，也不会开启网络共享或桥接。已有默认网关或固定 IPv4 地址的网卡会被拒绝修改。

恢复点会在网卡改动前保存。若程序被强制结束，下次启动会先尝试恢复；自动恢复未成功时，“恢复电脑网络”仍可再次使用。

<details>
<summary>恢复其他电脑的网卡</summary>

配置脚本会把原设置备份到 `data/network-backups`。需要恢复时，以管理员身份运行：

```powershell
powershell -ExecutionPolicy Bypass -File .\scripts\Restore-Network.ps1 -BackupPath ".\data\network-backups\对应的备份文件.json"
```

</details>

## 常见问题

**浏览器打不开聊天页面**

先看程序窗口中显示的本机地址并手动打开。新版会等本机服务就绪后再启动浏览器；没有第二台电脑或没有插网线，不会影响本机聊天页面。

**其他电脑打不开 `10.66.0.1:8080`**

确认主机已经点击“建立局域网”，再检查网线、交换机指示灯和每台电脑的地址是否重复。必要时点击“修复连接”。

**找不到正确的有线网卡**

确认 USB 网卡已连接交换机。只有一台电脑体验时可以忽略此项，不需要建立局域网。

**Windows 防火墙弹出提示**

选择允许在“专用网络”中通信即可。

---

<div align="center">Windows 11 · 免安装 · MIT License</div>
