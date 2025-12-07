using System.Text.RegularExpressions;

namespace MiniChatShared.Constants
{
    /// <summary>
    /// 网络相关常量定义
    /// 集中管理所有网络配置参数，便于统一修改和维护
    /// </summary>
    public static class NetworkConstants
    {
        /// <summary>
        /// TCP服务端口 - 用于客户端与服务器之间的主要通信
        /// </summary>
        public const int TCP_PORT = 5000;

        /// <summary>
        /// UDP组播端口 - 用于服务器发现广播
        /// </summary>
        public const int MULTICAST_PORT = 5001;

        /// <summary>
        /// 组播地址 - 局域网服务器发现使用的多播地址
        /// 239.0.0.0 - 239.255.255.255 是本地管理的组播地址范围
        /// </summary>
        public const string MULTICAST_ADDRESS = "239.0.0.1";

        /// <summary>
        /// 文件传输端口 - 用于文件发送和接收
        /// </summary>
        public const int FILE_PORT = 5002;

        /// <summary>
        /// 文件接收端口 - 客户端监听的文件接收端口
        /// </summary>
        public const int FILE_RECEIVE_PORT = 5003;

        /// <summary>
        /// 组播间隔时间（毫秒）- 服务器发送组播消息的间隔
        /// </summary>
        public const int MULTICAST_INTERVAL = 3000;

        /// <summary>
        /// 服务器发现超时时间（毫秒）- 客户端等待服务器响应的最大时间
        /// </summary>
        public const int DISCOVERY_TIMEOUT = 8000;

        /// <summary>
        /// 心跳间隔时间（毫秒）- 客户端发送心跳包的间隔
        /// </summary>
        public const int HEARTBEAT_INTERVAL = 30000;

        /// <summary>
        /// 缓冲区大小（字节）- 网络数据读取缓冲区
        /// </summary>
        public const int BUFFER_SIZE = 8192;

        /// <summary>
        /// 最大客户端连接数 - 防止DoS攻击
        /// </summary>
        public const int MAX_CLIENTS = 100;

        /// <summary>
        /// 最大文件大小（字节）- 50MB
        /// </summary>
        public const long MAX_FILE_SIZE = 50 * 1024 * 1024;

        /// <summary>
        /// 最大图片大小（字节）- 5MB
        /// </summary>
        public const long MAX_IMAGE_SIZE = 5 * 1024 * 1024;

        /// <summary>
        /// 最大消息内容长度
        /// </summary>
        public const int MAX_MESSAGE_LENGTH = 10000;

        /// <summary>
        /// 昵称最小长度
        /// </summary>
        public const int MIN_NICKNAME_LENGTH = 2;

        /// <summary>
        /// 昵称最大长度
        /// </summary>
        public const int MAX_NICKNAME_LENGTH = 20;
    }

    /// <summary>
    /// 安全验证工具类
    /// </summary>
    public static class SecurityValidator
    {
        // 昵称验证正则：中文、英文、数字、下划线，2-20字符
        private static readonly Regex NicknameRegex = new Regex(
            @"^[\u4e00-\u9fa5a-zA-Z0-9_]{2,20}$", 
            RegexOptions.Compiled);

        /// <summary>
        /// 验证昵称格式是否有效
        /// </summary>
        /// <param name="nickname">昵称</param>
        /// <returns>是否有效</returns>
        public static bool IsValidNickname(string? nickname)
        {
            if (string.IsNullOrWhiteSpace(nickname))
                return false;
            
            return NicknameRegex.IsMatch(nickname);
        }

        /// <summary>
        /// 获取昵称验证失败的原因
        /// </summary>
        /// <param name="nickname">昵称</param>
        /// <returns>错误原因，如果有效则返回null</returns>
        public static string? GetNicknameError(string? nickname)
        {
            if (string.IsNullOrWhiteSpace(nickname))
                return "昵称不能为空";
            
            if (nickname.Length < NetworkConstants.MIN_NICKNAME_LENGTH)
                return $"昵称长度不能少于{NetworkConstants.MIN_NICKNAME_LENGTH}个字符";
            
            if (nickname.Length > NetworkConstants.MAX_NICKNAME_LENGTH)
                return $"昵称长度不能超过{NetworkConstants.MAX_NICKNAME_LENGTH}个字符";
            
            if (!NicknameRegex.IsMatch(nickname))
                return "昵称只能包含中文、英文、数字和下划线";
            
            return null;
        }

        /// <summary>
        /// 验证文件路径是否安全（防止路径遍历攻击）
        /// </summary>
        /// <param name="filePath">文件路径</param>
        /// <param name="allowedDirectory">允许的目录（可选）</param>
        /// <returns>是否安全</returns>
        public static bool IsValidFilePath(string filePath, string? allowedDirectory = null)
        {
            if (string.IsNullOrWhiteSpace(filePath))
                return false;

            try
            {
                // 获取完整路径
                var fullPath = Path.GetFullPath(filePath);
                
                // 检查路径中是否包含危险字符
                if (filePath.Contains(".."))
                    return false;

                // 如果指定了允许的目录，验证文件是否在该目录下
                if (!string.IsNullOrEmpty(allowedDirectory))
                {
                    var allowedFullPath = Path.GetFullPath(allowedDirectory);
                    if (!fullPath.StartsWith(allowedFullPath, StringComparison.OrdinalIgnoreCase))
                        return false;
                }

                return true;
            }
            catch
            {
                return false;
            }
        }

        /// <summary>
        /// 验证消息内容是否有效
        /// </summary>
        /// <param name="content">消息内容</param>
        /// <returns>是否有效</returns>
        public static bool IsValidMessageContent(string? content)
        {
            if (string.IsNullOrEmpty(content))
                return true; // 空消息是允许的
            
            return content.Length <= NetworkConstants.MAX_MESSAGE_LENGTH;
        }

        /// <summary>
        /// 清理消息内容，移除潜在危险字符
        /// </summary>
        /// <param name="content">原始内容</param>
        /// <returns>清理后的内容</returns>
        public static string SanitizeContent(string? content)
        {
            if (string.IsNullOrEmpty(content))
                return string.Empty;
            
            // 移除控制字符（保留换行和制表符）
            var sanitized = new string(content.Where(c => 
                !char.IsControl(c) || c == '\n' || c == '\r' || c == '\t'
            ).ToArray());
            
            // 截断过长内容
            if (sanitized.Length > NetworkConstants.MAX_MESSAGE_LENGTH)
                sanitized = sanitized.Substring(0, NetworkConstants.MAX_MESSAGE_LENGTH);
            
            return sanitized;
        }
    }
}
