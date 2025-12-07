using System;
using System.Collections.Concurrent;
using System.Net;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;
using MiniChatShared.Constants;
using MiniChatShared.Models;
using MiniChatShared.Logging;
using MiniChatShared.History;
using MiniChatShared.Network;
using MiniChatServer.Client;

namespace MiniChatServer.Server
{
    /// <summary>
    /// 聊天服务器核心类
    /// 负责处理所有服务端逻辑，包括客户端连接、消息转发、文件传输等
    /// </summary>
    public class ChatServer
    {
        // TCP监听器，接受客户端连接
        private TcpListener _tcpListener = null!;
        
        // UDP组播发送器，用于服务器发现
        private UdpClient _multicastSender = null!;
        
        // 已连接客户端字典，以昵称为键
        private readonly ConcurrentDictionary<string, ClientConnection> _clients;
        
        // 取消令牌源，用于优雅关闭服务
        private readonly CancellationTokenSource _cts;
        
        // 日志记录器
        private readonly Logger _logger;
        
        // 聊天历史管理器
        private readonly ChatHistory _chatHistory;

        /// <summary>
        /// 构造函数，初始化服务器组件
        /// </summary>
        public ChatServer()
        {
            _clients = new ConcurrentDictionary<string, ClientConnection>();
            _cts = new CancellationTokenSource();
            _logger = new Logger("Server");
            _chatHistory = new ChatHistory("ServerChatHistory.xml");
        }

        /// <summary>
        /// 启动聊天服务器
        /// 初始化TCP监听器、UDP组播发送器，并启动各项后台任务
        /// </summary>
        public async Task StartAsync()
        {
            _logger.Log("服务端启动中...");

            // 创建并启动TCP监听器
            _tcpListener = new TcpListener(IPAddress.Any, NetworkConstants.TCP_PORT);
            _tcpListener.Start();
            _logger.Log($"TCP监听已启动: 端口 {NetworkConstants.TCP_PORT}");

            // 创建UDP组播发送器
            _multicastSender = new UdpClient();
            _logger.Log("组播发送器已创建");

            // 启动后台任务（不等待完成）
            _ = Task.Run(() => BroadcastServerInfoAsync(_cts.Token));  // 组播服务器信息
            _ = Task.Run(() => AcceptClientsAsync(_cts.Token));         // 接受客户端连接
            _ = Task.Run(() => StartFileServerAsync(_cts.Token));       // 文件传输服务

            // 输出服务器就绪信息
            _logger.Log("═══════════════════════════════════════");
            _logger.Log("     聊天室服务端已就绪");
            _logger.Log($"     TCP端口: {NetworkConstants.TCP_PORT}");
            _logger.Log($"     文件端口: {NetworkConstants.FILE_PORT}");
            _logger.Log($"     组播地址: {NetworkConstants.MULTICAST_ADDRESS}:{NetworkConstants.MULTICAST_PORT}");
            _logger.Log($"     最大连接数: {NetworkConstants.MAX_CLIENTS}");
            _logger.Log("═══════════════════════════════════════");

            await Task.CompletedTask;
        }

        /// <summary>
        /// 定期发送UDP组播消息，让客户端能够自动发现服务器
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task BroadcastServerInfoAsync(CancellationToken ct)
        {
            _logger.Log($"开始发送组播消息 (每{NetworkConstants.MULTICAST_INTERVAL / 1000}秒一次)");
            var endpoint = new IPEndPoint(IPAddress.Parse(NetworkConstants.MULTICAST_ADDRESS), NetworkConstants.MULTICAST_PORT);

            while (!ct.IsCancellationRequested)
            {
                try
                {
                    // 构建服务器发现信息
                    var serverInfo = new ServerDiscoveryInfo
                    {
                        Type = "ServerDiscovery",
                        TcpPort = NetworkConstants.TCP_PORT,
                        FilePort = NetworkConstants.FILE_PORT,
                        Timestamp = DateTime.Now
                    };

                    // 使用AOT安全的序列化方式
                    var json = JsonSerializer.Serialize(serverInfo, JsonContext.Default.ServerDiscoveryInfo);
                    var data = Encoding.UTF8.GetBytes(json);
                    await _multicastSender.SendAsync(data, data.Length, endpoint);

                    // 等待指定间隔后再次发送
                    await Task.Delay(NetworkConstants.MULTICAST_INTERVAL, ct);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"组播发送失败: {ex.Message}");
                    await Task.Delay(3000, ct); // 失败后等待3秒再重试
                }
            }
        }

        /// <summary>
        /// 循环接受客户端TCP连接
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task AcceptClientsAsync(CancellationToken ct)
        {
            while (!ct.IsCancellationRequested)
            {
                try
                {
                    // 检查连接数是否已达上限（防止DoS攻击）
                    if (_clients.Count >= NetworkConstants.MAX_CLIENTS)
                    {
                        _logger.LogWarning($"连接数已达上限 ({NetworkConstants.MAX_CLIENTS})，拒绝新连接");
                        await Task.Delay(1000, ct);
                        continue;
                    }

                    // 异步等待新的客户端连接
                    var tcpClient = await _tcpListener.AcceptTcpClientAsync(ct);
                    var clientEP = tcpClient.Client.RemoteEndPoint as IPEndPoint;
                    _logger.Log($"新客户端连接: {clientEP?.Address}:{clientEP?.Port}");

                    // 为每个客户端启动独立的处理任务
                    _ = Task.Run(() => HandleClientAsync(tcpClient, ct), ct);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"接受客户端连接失败: {ex.Message}");
                }
            }
        }

        /// <summary>
        /// 处理单个客户端的完整生命周期
        /// 包括登录验证、消息接收和断开连接处理
        /// </summary>
        /// <param name="tcpClient">TCP客户端对象</param>
        /// <param name="ct">取消令牌</param>
        private async Task HandleClientAsync(TcpClient tcpClient, CancellationToken ct)
        {
            NetworkStream? stream = null;
            ClientConnection? client = null;

            try
            {
                stream = tcpClient.GetStream();
                
                // 读取客户端发送的第一条消息（应该是登录请求）
                // 使用消息分帧协议读取完整消息
                var json = await MessageFraming.ReadMessageAsync(stream, ct);

                if (string.IsNullOrEmpty(json)) return;

                // 解析登录消息（使用AOT安全的反序列化）
                var loginMsg = JsonSerializer.Deserialize(json, JsonContext.Default.Message);

                // 验证登录请求的有效性
                if (loginMsg?.Type != "Login")
                {
                    await SendMessageAsync(stream, new Message
                    {
                        Type = "LoginResult",
                        Content = "登录失败: 无效请求类型",
                        Success = false
                    });
                    return;
                }

                // 验证昵称格式（防止注入攻击）
                var nicknameError = SecurityValidator.GetNicknameError(loginMsg.Nickname);
                if (nicknameError != null)
                {
                    await SendMessageAsync(stream, new Message
                    {
                        Type = "LoginResult",
                        Content = $"登录失败: {nicknameError}",
                        Success = false
                    });
                    _logger.LogWarning($"昵称验证失败: {nicknameError}");
                    return;
                }

                // 检查昵称是否已被占用
                if (_clients.ContainsKey(loginMsg.Nickname!))
                {
                    await SendMessageAsync(stream, new Message
                    {
                        Type = "LoginResult",
                        Content = $"昵称 '{loginMsg.Nickname}' 已被占用",
                        Success = false
                    });
                    _logger.LogWarning($"昵称冲突: {loginMsg.Nickname}");
                    return;
                }

                // 创建客户端连接对象
                client = new ClientConnection
                {
                    Nickname = loginMsg.Nickname!,
                    TcpClient = tcpClient,
                    Stream = stream,
                    IPAddress = (tcpClient.Client.RemoteEndPoint as IPEndPoint)?.Address.ToString(),
                    MessageQueue = new ConcurrentQueue<Message>()
                };

                // 将客户端添加到在线列表
                _clients.TryAdd(loginMsg.Nickname!, client);

                // 发送登录成功响应
                await SendMessageAsync(stream, new Message
                {
                    Type = "LoginResult",
                    Content = "登录成功",
                    Success = true
                });

                _logger.Log($"✓ 用户登录: {client.Nickname} ({client.IPAddress})");

                // 广播用户加入消息
                var joinMsg = new Message
                {
                    Type = "System",
                    Content = $"{client.Nickname} 加入了聊天室",
                    Timestamp = DateTime.Now
                };
                await BroadcastMessageAsync(joinMsg, client.Nickname);
                _chatHistory.SaveMessage(joinMsg);

                // 启动消息队列处理任务和消息接收任务
                _ = Task.Run(() => ProcessMessageQueueAsync(client, ct), ct);
                await ReceiveMessagesAsync(client, ct);
            }
            catch (OperationCanceledException)
            {
                // 正常取消，不记录错误
            }
            catch (Exception ex)
            {
                _logger.LogError($"处理客户端时出错: {ex.Message}");
            }
            finally
            {
                // 清理客户端连接
                if (client != null)
                {
                    _clients.TryRemove(client.Nickname, out _);
                    _logger.Log($"✗ 用户离开: {client.Nickname} ({client.IPAddress})");

                    // 广播用户离开消息
                    var leaveMsg = new Message
                    {
                        Type = "System",
                        Content = $"{client.Nickname} 离开了聊天室",
                        Timestamp = DateTime.Now
                    };
                    await BroadcastMessageAsync(leaveMsg, client.Nickname);
                    _chatHistory.SaveMessage(leaveMsg);
                }

                // 关闭连接
                stream?.Close();
                tcpClient.Close();
            }
        }

        /// <summary>
        /// 持续接收客户端发送的消息
        /// 使用消息分帧协议支持大消息（如图片）
        /// </summary>
        /// <param name="client">客户端连接对象</param>
        /// <param name="ct">取消令牌</param>
        private async Task ReceiveMessagesAsync(ClientConnection client, CancellationToken ct)
        {
            while (!ct.IsCancellationRequested && client.TcpClient.Connected)
            {
                try
                {
                    // 使用消息分帧协议读取完整消息
                    var json = await MessageFraming.ReadMessageAsync(client.Stream, ct);
                    if (json == null) break; // 客户端断开连接

                    // 解析消息（使用AOT安全的反序列化）
                    var message = JsonSerializer.Deserialize(json, JsonContext.Default.Message);

                    if (message != null)
                    {
                        // 填充发送者信息
                        message.Nickname = client.Nickname;
                        message.IPAddress = client.IPAddress;
                        message.Timestamp = DateTime.Now;

                        // 验证并清理消息内容
                        message.Content = SecurityValidator.SanitizeContent(message.Content);

                        // 记录接收到的消息（截断过长内容）
                        var logContent = message.Content?.Length > 50 
                            ? message.Content.Substring(0, 50) + "..." 
                            : message.Content;
                        _logger.Log($"收到消息 [{message.Type}] {client.Nickname}: {logContent}");

                        // 根据消息类型进行处理
                        switch (message.Type)
                        {
                            case "Text":
                                // 文本消息：广播给所有用户
                                await BroadcastMessageAsync(message, null);
                                _chatHistory.SaveMessage(message);
                                break;
                            case "Image":
                                // 图片消息：广播给其他用户（排除发送者，发送者不需要保存自己的图片）
                                await BroadcastMessageAsync(message, message.Nickname);
                                _logger.Log($"图片消息已广播: {message.FileName}");
                                break;
                            case "Heartbeat":
                                // 心跳包：静默处理，不做任何操作
                                break;
                            default:
                                _logger.LogWarning($"未知消息类型: {message.Type}");
                                break;
                        }
                    }
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"接收消息失败 ({client.Nickname}): {ex.Message}");
                    break;
                }
            }
        }

        /// <summary>
        /// 处理客户端的消息发送队列
        /// 从队列中取出消息并发送给客户端
        /// </summary>
        /// <param name="client">客户端连接对象</param>
        /// <param name="ct">取消令牌</param>
        private async Task ProcessMessageQueueAsync(ClientConnection client, CancellationToken ct)
        {
            while (!ct.IsCancellationRequested && client.TcpClient.Connected)
            {
                try
                {
                    // 尝试从队列中取出消息
                    if (client.MessageQueue.TryDequeue(out var message))
                    {
                        await SendMessageAsync(client.Stream, message);
                    }
                    else
                    {
                        // 队列为空时短暂等待，避免CPU空转
                        await Task.Delay(10, ct);
                    }
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"发送消息队列处理失败 ({client.Nickname}): {ex.Message}");
                    break;
                }
            }
        }

        /// <summary>
        /// 将消息广播给所有在线客户端
        /// </summary>
        /// <param name="message">要广播的消息</param>
        /// <param name="excludeNickname">要排除的用户昵称（通常是发送者自己）</param>
        private Task BroadcastMessageAsync(Message message, string? excludeNickname)
        {
            var targetCount = 0;
            
            // 将消息加入每个目标客户端的消息队列
            foreach (var client in _clients.Values)
            {
                if (client.Nickname != excludeNickname)
                {
                    client.MessageQueue.Enqueue(message);
                    targetCount++;
                }
            }

            _logger.Log($"广播消息: {message.Type} - {targetCount} 个客户端");
            return Task.CompletedTask;
        }

        /// <summary>
        /// 向指定网络流发送消息
        /// 使用消息分帧协议支持大消息
        /// </summary>
        /// <param name="stream">目标网络流</param>
        /// <param name="message">要发送的消息</param>
        private static async Task SendMessageAsync(NetworkStream stream, Message message)
        {
            // 使用AOT安全的序列化方式
            var json = JsonSerializer.Serialize(message, JsonContext.Default.Message);
            // 使用消息分帧协议发送（带长度前缀）
            await MessageFraming.WriteMessageAsync(stream, json);
        }

        /// <summary>
        /// 启动文件传输服务器
        /// 在独立端口上监听文件传输请求
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task StartFileServerAsync(CancellationToken ct)
        {
            var fileListener = new TcpListener(IPAddress.Any, NetworkConstants.FILE_PORT);
            fileListener.Start();
            _logger.Log($"文件传输服务已启动: 端口 {NetworkConstants.FILE_PORT}");

            while (!ct.IsCancellationRequested)
            {
                try
                {
                    var client = await fileListener.AcceptTcpClientAsync(ct);
                    _ = Task.Run(() => HandleFileTransferAsync(client, ct), ct);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"文件传输服务错误: {ex.Message}");
                }
            }
        }

        /// <summary>
        /// 处理单个文件传输请求
        /// 接收发送方的文件并转发给接收方
        /// </summary>
        /// <param name="client">发送方的TCP客户端</param>
        /// <param name="ct">取消令牌</param>
        private async Task HandleFileTransferAsync(TcpClient client, CancellationToken ct)
        {
            try
            {
                using var stream = client.GetStream();
                
                // 使用消息分帧协议读取文件传输头信息
                var headerJson = await MessageFraming.ReadMessageAsync(stream, ct);
                if (string.IsNullOrEmpty(headerJson)) return;

                var fileInfo = JsonSerializer.Deserialize(headerJson, JsonContext.Default.FileTransferInfo);

                if (fileInfo == null) return;

                // 验证文件大小限制（防止DoS攻击）
                if (fileInfo.FileSize > NetworkConstants.MAX_FILE_SIZE)
                {
                    _logger.LogWarning($"文件过大被拒绝: {fileInfo.FileName} ({fileInfo.FileSize} 字节)");
                    return;
                }

                // 验证发送者和接收者昵称
                if (!SecurityValidator.IsValidNickname(fileInfo.Sender) || 
                    !SecurityValidator.IsValidNickname(fileInfo.Receiver))
                {
                    _logger.LogWarning("文件传输: 无效的发送者或接收者昵称");
                    return;
                }

                _logger.Log($"文件传输: {fileInfo.FileName} ({fileInfo.FileSize} 字节) {fileInfo.Sender} -> {fileInfo.Receiver}");

                // 查找接收方客户端
                if (_clients.TryGetValue(fileInfo.Receiver, out var targetClient))
                {
                    // 连接到接收方的文件接收端口
                    using var forwardClient = new TcpClient(targetClient.IPAddress!, NetworkConstants.FILE_RECEIVE_PORT);
                    using var forwardStream = forwardClient.GetStream();

                    // 使用消息分帧协议转发文件头信息
                    await MessageFraming.WriteMessageAsync(forwardStream, headerJson);

                    // 转发文件数据
                    var buffer = new byte[NetworkConstants.BUFFER_SIZE];
                    long totalBytes = 0;

                    while (totalBytes < fileInfo.FileSize)
                    {
                        var bytesRead = await stream.ReadAsync(buffer, ct);
                        if (bytesRead == 0) break;

                        await forwardStream.WriteAsync(buffer.AsMemory(0, bytesRead), ct);
                        totalBytes += bytesRead;
                    }
                    await forwardStream.FlushAsync(ct);

                    _logger.Log($"文件传输完成: {fileInfo.FileName}");
                }
                else
                {
                    _logger.LogWarning($"文件传输: 接收者 '{fileInfo.Receiver}' 不在线");
                }
            }
            catch (OperationCanceledException)
            {
                // 正常取消
            }
            catch (Exception ex)
            {
                _logger.LogError($"文件传输失败: {ex.Message}");
            }
            finally
            {
                client.Close();
            }
        }
    }
}
