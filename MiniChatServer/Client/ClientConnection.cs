using System.Net.Sockets;
using System.Collections.Concurrent;
using MiniChatShared.Models;

namespace MiniChatServer.Client
{
    /// <summary>
    /// 客户端连接模型类
    /// 用于管理单个客户端的连接信息和消息队列
    /// </summary>
    public class ClientConnection
    {
        /// <summary>
        /// 客户端昵称（唯一标识）
        /// </summary>
        public string Nickname { get; set; } = string.Empty;

        /// <summary>
        /// TCP客户端对象
        /// </summary>
        public TcpClient TcpClient { get; set; } = null!;

        /// <summary>
        /// 网络流，用于数据读写
        /// </summary>
        public NetworkStream Stream { get; set; } = null!;

        /// <summary>
        /// 客户端IP地址
        /// </summary>
        public string? IPAddress { get; set; }

        /// <summary>
        /// 待发送消息队列
        /// 使用并发队列确保线程安全
        /// </summary>
        public ConcurrentQueue<Message> MessageQueue { get; set; } = new ConcurrentQueue<Message>();
    }
}
