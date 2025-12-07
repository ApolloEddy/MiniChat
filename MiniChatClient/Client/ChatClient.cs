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
using MiniChatClient.UI;

namespace MiniChatClient.Client
{
    /// <summary>
    /// 聊天客户端核心类
    /// 负责与服务器通信、消息收发和用户交互
    /// </summary>
    public class ChatClient
    {
        // TCP客户端，用于与服务器通信
        private TcpClient? _tcpClient;
        
        // 网络流，用于数据读写
        private NetworkStream? _stream;
        
        // UDP监听器，用于服务器发现
        private UdpClient? _multicastListener;
        
        // 当前用户昵称
        private string _nickname = string.Empty;
        
        // 服务器IP地址
        private string _serverIP = string.Empty;
        
        // 服务器TCP端口
        private int _serverTcpPort;
        
        // 服务器文件传输端口
        private int _serverFilePort;
        
        // 取消令牌源，用于优雅关闭客户端
        private readonly CancellationTokenSource _cts;
        
        // 日志记录器
        private Logger _logger;
        
        // 聊天历史管理器
        private ChatHistory? _chatHistory;
        
        // 待发送消息队列
        private readonly ConcurrentQueue<string> _pendingMessages;
        
        // UI渲染器
        private readonly UIRenderer _ui;
        
        // 文件接收监听器
        private TcpListener? _fileReceiveListener;
        
        // 接收文件保存目录
        private string _receiveDirectory = string.Empty;

        /// <summary>
        /// 构造函数，初始化客户端组件
        /// </summary>
        public ChatClient()
        {
            _cts = new CancellationTokenSource();
            _logger = new Logger("Client", silent: true);
            _pendingMessages = new ConcurrentQueue<string>();
            _ui = new UIRenderer();
        }

        /// <summary>
        /// 启动聊天客户端
        /// 包括用户登录、服务器发现、建立连接等完整流程
        /// </summary>
        public async Task StartAsync()
        {
            // 绘制欢迎界面
            _ui.DrawHeader();
            _ui.ShowMessage("欢迎使用局域网聊天室", ConsoleColor.Cyan);

            // 获取并验证用户昵称
            string? nickname = null;
            while (true)
            {
                Console.Write("\n请输入您的昵称 (2-20个字符，支持中英文、数字和下划线): ");
                nickname = Console.ReadLine();

                // 使用安全验证器验证昵称
                var error = SecurityValidator.GetNicknameError(nickname);
                if (error == null)
                {
                    _nickname = nickname!;
                    break;
                }
                
                _ui.ShowError(error);
            }

            // 初始化用户相关的日志和历史记录
            _chatHistory = new ChatHistory($"Client_{_nickname}_ChatHistory.xml");
            _logger.SetNickname(_nickname);
            _ui.SetNickname(_nickname);

            // 自动发现服务器
            _ui.ShowMessage("正在搜索服务器...", ConsoleColor.Yellow);

            if (!await DiscoverServerAsync())
            {
                // 自动发现失败，请求手动输入
                _ui.ShowError("未找到服务器,请手动输入服务器IP地址:");
                Console.Write("服务器IP: ");
                _serverIP = Console.ReadLine() ?? string.Empty;
                _serverTcpPort = NetworkConstants.TCP_PORT;
                _serverFilePort = NetworkConstants.FILE_PORT;
            }

            // 连接到服务器
            if (!await ConnectToServerAsync())
            {
                _ui.ShowError("连接服务器失败");
                Console.ReadKey();
                return;
            }

            // 连接成功，绘制聊天界面
            _ui.Clear();
            _ui.DrawChatInterface(_nickname);

            // 初始化接收文件目录
            _receiveDirectory = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "ReceivedFiles");
            if (!Directory.Exists(_receiveDirectory))
            {
                Directory.CreateDirectory(_receiveDirectory);
            }

            // 启动后台任务
            _ = Task.Run(() => ReceiveMessagesAsync(_cts.Token));       // 接收消息
            _ = Task.Run(() => SendHeartbeatAsync(_cts.Token));          // 发送心跳
            _ = Task.Run(() => ProcessPendingMessagesAsync(_cts.Token)); // 处理待发消息
            _ = Task.Run(() => StartFileReceiverAsync(_cts.Token));     // 文件接收服务

            // 处理用户输入（主线程）
            await HandleUserInputAsync();
        }

        /// <summary>
        /// 通过UDP组播自动发现局域网服务器
        /// </summary>
        /// <returns>是否成功发现服务器</returns>
        private async Task<bool> DiscoverServerAsync()
        {
            try
            {
                // 创建UDP客户端并配置组播
                _multicastListener = new UdpClient();
                _multicastListener.Client.SetSocketOption(SocketOptionLevel.Socket, SocketOptionName.ReuseAddress, true);
                _multicastListener.ExclusiveAddressUse = false;

                // 绑定到组播端口
                var localEP = new IPEndPoint(IPAddress.Any, NetworkConstants.MULTICAST_PORT);
                _multicastListener.Client.Bind(localEP);

                // 加入组播组
                var multicastAddress = IPAddress.Parse(NetworkConstants.MULTICAST_ADDRESS);
                _multicastListener.JoinMulticastGroup(multicastAddress);

                _logger.Log("开始监听组播消息...");

                // 设置超时：等待服务器组播消息或超时
                using var timeoutCts = new CancellationTokenSource(NetworkConstants.DISCOVERY_TIMEOUT);
                
                try
                {
                    var result = await _multicastListener.ReceiveAsync(timeoutCts.Token);
                    
                    // 收到组播消息，解析服务器信息（使用AOT安全的反序列化）
                    var json = Encoding.UTF8.GetString(result.Buffer);
                    var serverInfo = JsonSerializer.Deserialize(json, JsonContext.Default.ServerDiscoveryInfo);

                    if (serverInfo != null)
                    {
                        _serverIP = result.RemoteEndPoint.Address.ToString();
                        _serverTcpPort = serverInfo.TcpPort;
                        _serverFilePort = serverInfo.FilePort;

                        _logger.Log($"发现服务器: {_serverIP}:{_serverTcpPort}");
                        _ui.ShowMessage($"✓ 发现服务器: {_serverIP}", ConsoleColor.Green);
                        return true;
                    }
                }
                catch (OperationCanceledException)
                {
                    // 超时
                }

                return false;
            }
            catch (Exception ex)
            {
                _logger.LogError($"服务器发现失败: {ex.Message}");
                return false;
            }
            finally
            {
                _multicastListener?.Close();
            }
        }

        /// <summary>
        /// 连接到服务器并完成登录
        /// </summary>
        /// <returns>是否连接成功</returns>
        private async Task<bool> ConnectToServerAsync()
        {
            try
            {
                // 建立TCP连接
                _tcpClient = new TcpClient();
                await _tcpClient.ConnectAsync(_serverIP, _serverTcpPort);
                _stream = _tcpClient.GetStream();

                // 发送登录请求
                var loginMsg = new Message
                {
                    Type = "Login",
                    Nickname = _nickname,
                    Timestamp = DateTime.Now
                };

                await SendMessageAsync(loginMsg);

                // 等待登录响应（使用消息分帧协议读取完整消息）
                var json = await MessageFraming.ReadMessageAsync(_stream);
                if (string.IsNullOrEmpty(json))
                {
                    _ui.ShowError("服务器断开连接");
                    return false;
                }
                var response = JsonSerializer.Deserialize(json, JsonContext.Default.Message);

                if (response?.Success == true)
                {
                    _logger.Log($"登录成功: {_nickname}");
                    _ui.ShowMessage("✓ 登录成功!", ConsoleColor.Green);
                    await Task.Delay(1000);
                    return true;
                }
                else
                {
                    _ui.ShowError($"登录失败: {response?.Content}");
                    _logger.LogError($"登录失败: {response?.Content}");
                    return false;
                }
            }
            catch (Exception ex)
            {
                _logger.LogError($"连接服务器失败: {ex.Message}");
                _ui.ShowError($"连接失败: {ex.Message}");
                return false;
            }
        }

        /// <summary>
        /// 持续接收服务器推送的消息
        /// 使用消息分帧协议支持大消息（如图片）
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task ReceiveMessagesAsync(CancellationToken ct)
        {
            while (!ct.IsCancellationRequested && _tcpClient?.Connected == true)
            {
                try
                {
                    // 使用消息分帧协议读取完整消息
                    var json = await MessageFraming.ReadMessageAsync(_stream!, ct);
                    if (json == null) break;

                    // 解析消息（使用AOT安全的反序列化）
                    var message = JsonSerializer.Deserialize(json, JsonContext.Default.Message);

                    if (message != null)
                    {
                        // 保存到聊天历史
                        _chatHistory?.SaveMessage(message);

                        // 根据消息类型显示
                        switch (message.Type)
                        {
                            case "Text":
                                _ui.DrawMessage(message);
                                break;
                            case "Image":
                                // 保存接收到的图片到本地
                                await SaveReceivedImageAsync(message);
                                break;
                            case "System":
                                _ui.DrawSystemMessage(message.Content ?? "", message.Timestamp);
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
                    _logger.LogError($"接收消息失败: {ex.Message}");
                    _ui.ShowError("与服务器的连接已断开");
                    break;
                }
            }
        }

        /// <summary>
        /// 定期发送心跳包保持连接活跃
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task SendHeartbeatAsync(CancellationToken ct)
        {
            while (!ct.IsCancellationRequested && _tcpClient?.Connected == true)
            {
                try
                {
                    // 构建心跳消息
                    var heartbeat = new Message
                    {
                        Type = "Heartbeat",
                        Nickname = _nickname,
                        Timestamp = DateTime.Now
                    };

                    // 发送心跳
                    await SendMessageAsync(heartbeat);
                    
                    // 等待下一次心跳
                    await Task.Delay(NetworkConstants.HEARTBEAT_INTERVAL, ct);
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"心跳发送失败: {ex.Message}");
                    break;
                }
            }
        }

        /// <summary>
        /// 处理待发送消息队列
        /// 从队列中取出用户输入的消息并发送
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task ProcessPendingMessagesAsync(CancellationToken ct)
        {
            while (!ct.IsCancellationRequested)
            {
                try
                {
                    if (_pendingMessages.TryDequeue(out var messageContent))
                    {
                        // 验证消息内容
                        if (!SecurityValidator.IsValidMessageContent(messageContent))
                        {
                            _ui.ShowError($"消息过长，最大允许{NetworkConstants.MAX_MESSAGE_LENGTH}个字符");
                            continue;
                        }

                        // 清理消息内容
                        var sanitizedContent = SecurityValidator.SanitizeContent(messageContent);

                        // 构建文本消息
                        var message = new Message
                        {
                            Type = "Text",
                            Nickname = _nickname,
                            Content = sanitizedContent,
                            Timestamp = DateTime.Now
                        };

                        // 发送消息到服务器（服务器会广播回来，避免重复显示）
                        await SendMessageAsync(message);

                        // 短暂延迟避免发送过快
                        await Task.Delay(100, ct);
                    }
                    else
                    {
                        // 队列为空时短暂等待
                        await Task.Delay(50, ct);
                    }
                }
                catch (OperationCanceledException)
                {
                    break;
                }
                catch (Exception ex)
                {
                    _logger.LogError($"发送待发消息失败: {ex.Message}");
                }
            }
        }

        /// <summary>
        /// 处理用户控制台输入
        /// 支持普通消息和命令（/quit, /image, /file）
        /// </summary>
        private async Task HandleUserInputAsync()
        {
            while (_tcpClient?.Connected == true)
            {
                try
                {
                    var input = Console.ReadLine();

                    // 忽略空输入
                    if (string.IsNullOrWhiteSpace(input))
                        continue;

                    // 处理退出命令
                    if (input.Equals("/quit", StringComparison.OrdinalIgnoreCase) || 
                        input.Equals("/exit", StringComparison.OrdinalIgnoreCase))
                    {
                        _ui.ShowMessage("正在退出...", ConsoleColor.Yellow);
                        break;
                    }

                    // 处理帮助命令
                    if (input.Equals("/help", StringComparison.OrdinalIgnoreCase))
                    {
                        ShowHelp();
                        continue;
                    }

                    // 处理文件发送命令: /file <用户名> <文件路径>
                    if (input.StartsWith("/file ", StringComparison.OrdinalIgnoreCase))
                    {
                        var parts = input.Split(' ', 3);
                        if (parts.Length >= 3)
                        {
                            // 移除文件路径可能的引号包裹
                            var filePath = parts[2].Trim('"', '\'');
                            await SendFileAsync(parts[1], filePath);
                        }
                        else
                        {
                            _ui.ShowError("用法: /file <用户名> <文件路径>");
                        }
                        continue;
                    }

                    // 处理图片发送命令: /image <图片路径>
                    if (input.StartsWith("/image ", StringComparison.OrdinalIgnoreCase))
                    {
                        // 提取路径并移除可能的引号包裹
                        var imagePath = input.Substring(7).Trim();
                        imagePath = imagePath.Trim('"', '\'');
                        await SendImageAsync(imagePath);
                        continue;
                    }

                    // 普通文本消息，加入发送队列
                    _pendingMessages.Enqueue(input);
                }
                catch (Exception ex)
                {
                    _logger.LogError($"处理输入失败: {ex.Message}");
                }
            }

            // 清理资源
            _cts.Cancel();
            _stream?.Close();
            _tcpClient?.Close();
        }

        /// <summary>
        /// 显示帮助信息
        /// </summary>
        private void ShowHelp()
        {
            _ui.ShowMessage("\n可用命令:", ConsoleColor.Cyan);
            _ui.ShowMessage("  /help              - 显示此帮助", ConsoleColor.White);
            _ui.ShowMessage("  /quit 或 /exit     - 退出聊天室", ConsoleColor.White);
            _ui.ShowMessage("  /image <路径>      - 发送图片", ConsoleColor.White);
            _ui.ShowMessage("  /file <用户> <路径> - 发送文件给指定用户\n", ConsoleColor.White);
        }

        /// <summary>
        /// 发送消息到服务器
        /// 使用消息分帧协议支持大消息
        /// </summary>
        /// <param name="message">消息对象</param>
        private async Task SendMessageAsync(Message message)
        {
            // 使用AOT安全的序列化方式
            var json = JsonSerializer.Serialize(message, JsonContext.Default.Message);
            // 使用消息分帧协议发送（带长度前缀）
            await MessageFraming.WriteMessageAsync(_stream!, json);
        }

        /// <summary>
        /// 发送文件给指定用户
        /// </summary>
        /// <param name="receiver">接收者昵称</param>
        /// <param name="filePath">文件路径</param>
        private async Task SendFileAsync(string receiver, string filePath)
        {
            try
            {
                // 验证接收者昵称
                if (!SecurityValidator.IsValidNickname(receiver))
                {
                    _ui.ShowError("无效的接收者昵称");
                    return;
                }

                // 验证文件路径安全性（防止路径遍历攻击）
                if (!SecurityValidator.IsValidFilePath(filePath))
                {
                    _ui.ShowError("无效的文件路径");
                    return;
                }

                // 检查文件是否存在
                if (!File.Exists(filePath))
                {
                    _ui.ShowError("文件不存在");
                    return;
                }

                // 获取文件信息并验证大小
                var fileInfo = new FileInfo(filePath);
                if (fileInfo.Length > NetworkConstants.MAX_FILE_SIZE)
                {
                    _ui.ShowError($"文件过大，最大允许 {NetworkConstants.MAX_FILE_SIZE / 1024 / 1024}MB");
                    return;
                }

                var transferInfo = new FileTransferInfo
                {
                    Sender = _nickname,
                    Receiver = receiver,
                    FileName = fileInfo.Name,
                    FileSize = fileInfo.Length
                };

                // 连接到服务器的文件传输端口
                using var fileClient = new TcpClient(_serverIP, _serverFilePort);
                using var fileStream = fileClient.GetStream();

                // 发送文件头信息（使用长度前缀协议）
                var headerJson = JsonSerializer.Serialize(transferInfo, JsonContext.Default.FileTransferInfo);
                await MessageFraming.WriteMessageAsync(fileStream, headerJson);

                // 发送文件内容（分块发送）
                using var fs = File.OpenRead(filePath);
                var buffer = new byte[NetworkConstants.BUFFER_SIZE];
                int bytesRead;
                while ((bytesRead = await fs.ReadAsync(buffer)) > 0)
                {
                    await fileStream.WriteAsync(buffer.AsMemory(0, bytesRead));
                }
                await fileStream.FlushAsync();

                _ui.ShowMessage($"✓ 文件已发送: {fileInfo.Name}", ConsoleColor.Green);
                _logger.Log($"文件发送完成: {fileInfo.Name} -> {receiver}");
            }
            catch (Exception ex)
            {
                _ui.ShowError($"文件发送失败: {ex.Message}");
                _logger.LogError($"文件发送失败: {ex.Message}");
            }
        }

        /// <summary>
        /// 发送图片（以Base64编码方式）
        /// </summary>
        /// <param name="imagePath">图片文件路径</param>
        private async Task SendImageAsync(string imagePath)
        {
            try
            {
                // 验证文件路径安全性（防止路径遍历攻击）
                if (!SecurityValidator.IsValidFilePath(imagePath))
                {
                    _ui.ShowError("无效的图片路径");
                    return;
                }

                // 检查文件是否存在
                if (!File.Exists(imagePath))
                {
                    _ui.ShowError("图片不存在");
                    return;
                }

                // 验证图片大小
                var fileInfo = new FileInfo(imagePath);
                if (fileInfo.Length > NetworkConstants.MAX_IMAGE_SIZE)
                {
                    _ui.ShowError($"图片过大，最大允许 {NetworkConstants.MAX_IMAGE_SIZE / 1024 / 1024}MB");
                    return;
                }

                // 将图片转换为Base64编码
                var imageData = Convert.ToBase64String(await File.ReadAllBytesAsync(imagePath));
                
                // 构建图片消息
                var message = new Message
                {
                    Type = "Image",
                    Nickname = _nickname,
                    Content = imageData,
                    FileName = Path.GetFileName(imagePath),
                    Timestamp = DateTime.Now
                };

                // 发送消息
                await SendMessageAsync(message);
                _ui.ShowMessage($"✓ 图片已发送: {Path.GetFileName(imagePath)}", ConsoleColor.Green);
                _logger.Log($"图片发送: {Path.GetFileName(imagePath)}");
            }
            catch (Exception ex)
            {
                _ui.ShowError($"图片发送失败: {ex.Message}");
                _logger.LogError($"图片发送失败: {ex.Message}");
            }
        }

        /// <summary>
        /// 保存接收到的图片消息到本地
        /// </summary>
        /// <param name="message">包含Base64图片数据的消息</param>
        private async Task SaveReceivedImageAsync(Message message)
        {
            try
            {
                if (string.IsNullOrEmpty(message.Content) || string.IsNullOrEmpty(message.FileName))
                {
                    _ui.ShowMessage($"[{message.Timestamp:HH:mm:ss}] {message.Nickname} 发送了图片（无法保存：数据无效）", ConsoleColor.Magenta);
                    return;
                }

                // 解码Base64图片数据
                var imageData = Convert.FromBase64String(message.Content);
                
                // 生成安全的文件名（防止路径遍历）
                var safeFileName = Path.GetFileName(message.FileName);
                var timestamp = DateTime.Now.ToString("yyyyMMdd_HHmmss");
                var finalFileName = $"{message.Nickname}_{timestamp}_{safeFileName}";
                var filePath = Path.Combine(_receiveDirectory, finalFileName);

                // 保存图片到文件
                await File.WriteAllBytesAsync(filePath, imageData);

                _ui.ShowMessage($"[{message.Timestamp:HH:mm:ss}] {message.Nickname} 发送了图片: {message.FileName} (已保存到 ReceivedFiles)", ConsoleColor.Magenta);
                _logger.Log($"图片已保存: {finalFileName}");
            }
            catch (FormatException)
            {
                _ui.ShowMessage($"[{message.Timestamp:HH:mm:ss}] {message.Nickname} 发送了图片: {message.FileName} (Base64解码失败)", ConsoleColor.Red);
                _logger.LogError($"图片Base64解码失败: {message.FileName}");
            }
            catch (Exception ex)
            {
                _ui.ShowMessage($"[{message.Timestamp:HH:mm:ss}] {message.Nickname} 发送了图片: {message.FileName} (保存失败: {ex.Message})", ConsoleColor.Red);
                _logger.LogError($"图片保存失败: {ex.Message}");
            }
        }

        /// <summary>
        /// 启动文件接收服务
        /// 监听FILE_RECEIVE_PORT端口，接收服务器转发的文件
        /// </summary>
        /// <param name="ct">取消令牌</param>
        private async Task StartFileReceiverAsync(CancellationToken ct)
        {
            try
            {
                // 启动TCP监听器
                _fileReceiveListener = new TcpListener(IPAddress.Any, NetworkConstants.FILE_RECEIVE_PORT);
                _fileReceiveListener.Start();
                _logger.Log($"文件接收服务已启动: 端口 {NetworkConstants.FILE_RECEIVE_PORT}");

                while (!ct.IsCancellationRequested)
                {
                    try
                    {
                        // 等待来自服务器的文件传输连接
                        var client = await _fileReceiveListener.AcceptTcpClientAsync(ct);
                        _ = Task.Run(() => HandleIncomingFileAsync(client, ct), ct);
                    }
                    catch (OperationCanceledException)
                    {
                        break;
                    }
                    catch (Exception ex)
                    {
                        _logger.LogError($"文件接收服务错误: {ex.Message}");
                    }
                }
            }
            catch (SocketException ex)
            {
                _logger.LogError($"无法启动文件接收服务（端口 {NetworkConstants.FILE_RECEIVE_PORT} 可能被占用）: {ex.Message}");
            }
            catch (Exception ex)
            {
                _logger.LogError($"文件接收服务启动失败: {ex.Message}");
            }
            finally
            {
                _fileReceiveListener?.Stop();
            }
        }

        /// <summary>
        /// 处理接收到的文件传输
        /// 从服务器接收文件数据并保存到本地
        /// </summary>
        /// <param name="client">TCP客户端连接</param>
        /// <param name="ct">取消令牌</param>
        private async Task HandleIncomingFileAsync(TcpClient client, CancellationToken ct)
        {
            try
            {
                using var stream = client.GetStream();
                
                // 使用消息分帧协议读取文件头信息
                var headerJson = await MessageFraming.ReadMessageAsync(stream, ct);
                if (string.IsNullOrEmpty(headerJson))
                {
                    _logger.LogError("文件接收失败: 未收到文件头信息");
                    return;
                }

                // 解析文件传输头信息
                var fileInfo = JsonSerializer.Deserialize(headerJson, JsonContext.Default.FileTransferInfo);

                if (fileInfo == null)
                {
                    _logger.LogError("文件接收失败: 无效的文件头信息");
                    return;
                }

                // 验证文件大小
                if (fileInfo.FileSize > NetworkConstants.MAX_FILE_SIZE)
                {
                    _ui.ShowError($"拒绝接收文件: {fileInfo.FileName} (文件过大)");
                    return;
                }

                // 生成安全的文件名
                var safeFileName = Path.GetFileName(fileInfo.FileName);
                var timestamp = DateTime.Now.ToString("yyyyMMdd_HHmmss");
                var finalFileName = $"{fileInfo.Sender}_{timestamp}_{safeFileName}";
                var filePath = Path.Combine(_receiveDirectory, finalFileName);

                // 接收并保存文件数据
                using var fileStream = File.Create(filePath);
                var buffer = new byte[NetworkConstants.BUFFER_SIZE];
                long totalReceived = 0;

                while (totalReceived < fileInfo.FileSize)
                {
                    int bytesRead = await stream.ReadAsync(buffer, ct);
                    if (bytesRead == 0) break;

                    await fileStream.WriteAsync(buffer.AsMemory(0, bytesRead), ct);
                    totalReceived += bytesRead;
                }

                if (totalReceived >= fileInfo.FileSize)
                {
                    _ui.ShowMessage($"✓ 收到文件: {fileInfo.FileName} (来自 {fileInfo.Sender}，已保存到 ReceivedFiles)", ConsoleColor.Green);
                    _logger.Log($"文件接收完成: {finalFileName} ({totalReceived} 字节)");
                }
                else
                {
                    _ui.ShowError($"文件接收不完整: {fileInfo.FileName} (收到 {totalReceived}/{fileInfo.FileSize} 字节)");
                    _logger.LogError($"文件接收不完整: {finalFileName}");
                }
            }
            catch (OperationCanceledException)
            {
                // 正常取消
            }
            catch (Exception ex)
            {
                _ui.ShowError($"文件接收失败: {ex.Message}");
                _logger.LogError($"文件接收失败: {ex.Message}");
            }
            finally
            {
                client.Close();
            }
        }
    }
}
