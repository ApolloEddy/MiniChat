using System.Text.Json.Serialization;

namespace MiniChatShared.Models
{
    /// <summary>
    /// 消息模型类
    /// 用于客户端与服务器之间传输的所有消息类型
    /// </summary>
    public class Message
    {
        /// <summary>
        /// 消息类型
        /// 可选值: Login(登录), LoginResult(登录结果), Text(文本消息), 
        /// Image(图片), File(文件), System(系统消息), Heartbeat(心跳)
        /// </summary>
        public string Type { get; set; } = string.Empty;

        /// <summary>
        /// 发送者昵称
        /// </summary>
        public string? Nickname { get; set; }

        /// <summary>
        /// 发送者IP地址
        /// </summary>
        public string? IPAddress { get; set; }

        /// <summary>
        /// 消息内容
        /// 对于文本消息是文字内容，对于图片是Base64编码的数据
        /// </summary>
        public string? Content { get; set; }

        /// <summary>
        /// 消息时间戳
        /// </summary>
        public DateTime Timestamp { get; set; }

        /// <summary>
        /// 操作是否成功（用于登录结果等响应消息）
        /// </summary>
        public bool Success { get; set; }

        /// <summary>
        /// 文件名（用于图片和文件消息）
        /// </summary>
        public string? FileName { get; set; }

        /// <summary>
        /// 文件大小（字节）
        /// </summary>
        public long FileSize { get; set; }
    }

    /// <summary>
    /// 文件传输信息类
    /// 用于文件传输时的元数据
    /// </summary>
    public class FileTransferInfo
    {
        /// <summary>
        /// 发送者昵称
        /// </summary>
        public string Sender { get; set; } = string.Empty;

        /// <summary>
        /// 接收者昵称
        /// </summary>
        public string Receiver { get; set; } = string.Empty;

        /// <summary>
        /// 文件名
        /// </summary>
        public string FileName { get; set; } = string.Empty;

        /// <summary>
        /// 文件大小（字节）
        /// </summary>
        public long FileSize { get; set; }
    }

    /// <summary>
    /// 服务器发现信息类
    /// 用于UDP组播发现服务器时的数据结构
    /// </summary>
    public class ServerDiscoveryInfo
    {
        /// <summary>
        /// 消息类型，固定为 "ServerDiscovery"
        /// </summary>
        public string Type { get; set; } = "ServerDiscovery";

        /// <summary>
        /// TCP服务端口
        /// </summary>
        public int TcpPort { get; set; }

        /// <summary>
        /// 文件传输端口
        /// </summary>
        public int FilePort { get; set; }

        /// <summary>
        /// 时间戳
        /// </summary>
        public DateTime Timestamp { get; set; }
    }

    /// <summary>
    /// JSON序列化上下文（用于AOT编译优化，消除反射警告）
    /// </summary>
    [JsonSourceGenerationOptions(WriteIndented = false)]
    [JsonSerializable(typeof(Message))]
    [JsonSerializable(typeof(FileTransferInfo))]
    [JsonSerializable(typeof(ServerDiscoveryInfo))]
    public partial class JsonContext : JsonSerializerContext
    {
    }
}
