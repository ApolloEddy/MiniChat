# MiniChat - 局域网聊天室

<p align="center">
  <img src="https://img.shields.io/badge/Version-1.0.0--beta-orange" alt="Version">
  <img src="https://img.shields.io/badge/.NET-8.0-blue" alt=".NET 8.0">
  <img src="https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-green" alt="Platform">
  <img src="https://img.shields.io/badge/License-MIT-yellow" alt="License">
</p>

MiniChat 是一个基于 .NET 8.0 开发的轻量级局域网聊天室应用程序，支持自动服务器发现、实时消息通信、文件传输和图片共享等功能。

## ✨ 功能特性

### 服务端功能
- 🌐 **TCP 通信** - 稳定的 TCP 连接，支持多客户端并发
- 📡 **UDP 组播** - 自动服务器发现，无需手动配置 IP
- 👥 **用户管理** - 昵称验证、冲突检测、在线列表维护
- 📢 **消息广播** - 实时消息推送到所有在线用户
- 📁 **文件中转** - 支持用户间文件传输
- 📝 **日志记录** - 完整的运行日志和聊天历史

### 客户端功能
- 🔍 **自动发现** - UDP 组播自动发现局域网服务器
- 💬 **实时聊天** - 发送和接收文本消息
- 🖼️ **图片发送** - 支持发送图片（Base64 编码）
- 📤 **文件发送** - 向指定用户发送文件
- 💓 **心跳保活** - 自动保持连接活跃
- 🎨 **彩色界面** - 美观的控制台 UI

## 🚀 快速开始

### 环境要求
- [.NET 8.0 SDK](https://dotnet.microsoft.com/download/dotnet/8.0)

### 编译运行

```bash
# 克隆项目
git clone <repository-url>
cd MiniChat

# 编译解决方案
dotnet build MiniChat.sln

# 启动服务端
dotnet run --project MiniChatServer

# 启动客户端（新终端窗口）
dotnet run --project MiniChatClient
```

### 使用说明

1. **启动服务端** - 首先运行 MiniChatServer
2. **启动客户端** - 运行 MiniChatClient
3. **输入昵称** - 支持中英文、数字和下划线（2-20字符）
4. **开始聊天** - 直接输入消息发送

### 客户端命令

| 命令 | 说明 |
|------|------|
| `/help` | 显示帮助信息 |
| `/quit` 或 `/exit` | 退出聊天室 |
| `/image <路径>` | 发送图片 |
| `/file <用户> <路径>` | 发送文件给指定用户 |

## 📁 项目结构

```
MiniChat/
├── MiniChat.sln              # 解决方案文件
├── README.md                 # 项目说明
├── CHANGELOG.md              # 更新日志
│
├── MiniChatShared/           # 共享类库
│   ├── Constants/
│   │   ├── NetworkConstants.cs    # 网络常量和安全验证
│   │   └── AppVersion.cs          # 版本信息
│   ├── Models/
│   │   └── Message.cs             # 消息模型
│   ├── Logging/
│   │   └── Logger.cs              # 日志记录器
│   └── History/
│       └── ChatHistory.cs         # 聊天历史管理
│
├── MiniChatServer/           # 服务端
│   ├── Server/
│   │   └── ChatServer.cs          # 服务器核心类
│   ├── Client/
│   │   └── ClientConnection.cs    # 客户端连接模型
│   └── Program.cs                 # 入口文件
│
└── MiniChatClient/           # 客户端
    ├── Client/
    │   └── ChatClient.cs          # 客户端核心类
    ├── UI/
    │   └── UIRenderer.cs          # UI渲染器
    └── Program.cs                 # 入口文件
```

## 🔧 配置参数

主要配置在 `MiniChatShared/Constants/NetworkConstants.cs`:

| 参数 | 默认值 | 说明 |
|------|--------|------|
| `TCP_PORT` | 5000 | TCP 服务端口 |
| `MULTICAST_PORT` | 5001 | UDP 组播端口 |
| `FILE_PORT` | 5002 | 文件传输端口 |
| `MAX_CLIENTS` | 100 | 最大连接数 |
| `MAX_FILE_SIZE` | 50MB | 最大文件大小 |
| `MAX_IMAGE_SIZE` | 5MB | 最大图片大小 |

## 🔒 安全特性

- ✅ **昵称验证** - 仅允许安全字符，防止注入攻击
- ✅ **路径验证** - 防止路径遍历攻击
- ✅ **文件大小限制** - 防止资源耗尽攻击
- ✅ **连接数限制** - 防止 DoS 攻击
- ✅ **消息清理** - 移除危险控制字符
- ✅ **IP 脱敏** - 日志中部分隐藏 IP 地址

## 🛠️ 技术栈

- **.NET 8.0** - 跨平台运行时
- **TCP/UDP** - 网络通信
- **System.Text.Json** - JSON 序列化（AOT 安全）
- **ConcurrentDictionary** - 线程安全集合
- **XML** - 聊天历史存储

## 📄 许可证

MIT License

## 🤝 贡献

欢迎提交 Issue 和 Pull Request！
