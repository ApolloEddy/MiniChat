using System;
using System.IO;
using System.Net.Sockets;
using System.Text;
using System.Threading;
using System.Threading.Tasks;

namespace MiniChatShared.Network
{
    /// <summary>
    /// 消息分帧工具类
    /// 使用长度前缀协议处理大消息的发送和接收
    /// 协议格式: [4字节消息长度(BigEndian)] + [消息内容]
    /// </summary>
    public static class MessageFraming
    {
        /// <summary>
        /// 最大消息大小（10MB）- 防止内存溢出攻击
        /// </summary>
        public const int MAX_MESSAGE_SIZE = 10 * 1024 * 1024;

        /// <summary>
        /// 读取缓冲区大小
        /// </summary>
        private const int READ_BUFFER_SIZE = 8192;

        /// <summary>
        /// 写入带长度前缀的消息到网络流
        /// </summary>
        /// <param name="stream">网络流</param>
        /// <param name="message">消息内容（UTF-8字符串）</param>
        /// <param name="ct">取消令牌</param>
        public static async Task WriteMessageAsync(NetworkStream stream, string message, CancellationToken ct = default)
        {
            // 将消息编码为字节数组
            var messageBytes = Encoding.UTF8.GetBytes(message);
            
            // 验证消息大小
            if (messageBytes.Length > MAX_MESSAGE_SIZE)
            {
                throw new InvalidOperationException($"消息过大，最大允许 {MAX_MESSAGE_SIZE / 1024 / 1024}MB");
            }

            // 创建长度前缀（4字节，BigEndian）
            var lengthPrefix = new byte[4];
            lengthPrefix[0] = (byte)(messageBytes.Length >> 24);
            lengthPrefix[1] = (byte)(messageBytes.Length >> 16);
            lengthPrefix[2] = (byte)(messageBytes.Length >> 8);
            lengthPrefix[3] = (byte)(messageBytes.Length);

            // 发送长度前缀
            await stream.WriteAsync(lengthPrefix, ct);
            
            // 发送消息内容
            await stream.WriteAsync(messageBytes, ct);
            
            // 确保数据立即发送
            await stream.FlushAsync(ct);
        }

        /// <summary>
        /// 从网络流读取带长度前缀的完整消息
        /// </summary>
        /// <param name="stream">网络流</param>
        /// <param name="ct">取消令牌</param>
        /// <returns>完整消息内容（UTF-8字符串），如果连接关闭返回null</returns>
        public static async Task<string?> ReadMessageAsync(NetworkStream stream, CancellationToken ct = default)
        {
            // 读取4字节长度前缀
            var lengthPrefix = new byte[4];
            var bytesRead = await ReadExactAsync(stream, lengthPrefix, 0, 4, ct);
            
            if (bytesRead < 4)
            {
                // 连接已关闭
                return null;
            }

            // 解析消息长度（BigEndian）
            int messageLength = (lengthPrefix[0] << 24) |
                               (lengthPrefix[1] << 16) |
                               (lengthPrefix[2] << 8) |
                               lengthPrefix[3];

            // 验证消息长度
            if (messageLength <= 0 || messageLength > MAX_MESSAGE_SIZE)
            {
                throw new InvalidOperationException($"无效的消息长度: {messageLength}");
            }

            // 读取完整消息内容
            var messageBytes = new byte[messageLength];
            bytesRead = await ReadExactAsync(stream, messageBytes, 0, messageLength, ct);

            if (bytesRead < messageLength)
            {
                // 连接意外关闭
                return null;
            }

            return Encoding.UTF8.GetString(messageBytes);
        }

        /// <summary>
        /// 精确读取指定字节数的数据
        /// 循环读取直到读满指定字节或连接关闭
        /// </summary>
        /// <param name="stream">网络流</param>
        /// <param name="buffer">目标缓冲区</param>
        /// <param name="offset">起始偏移量</param>
        /// <param name="count">需要读取的字节数</param>
        /// <param name="ct">取消令牌</param>
        /// <returns>实际读取的字节数</returns>
        private static async Task<int> ReadExactAsync(NetworkStream stream, byte[] buffer, int offset, int count, CancellationToken ct)
        {
            int totalRead = 0;

            while (totalRead < count)
            {
                int bytesRead = await stream.ReadAsync(
                    buffer.AsMemory(offset + totalRead, count - totalRead), 
                    ct);

                if (bytesRead == 0)
                {
                    // 连接已关闭
                    break;
                }

                totalRead += bytesRead;
            }

            return totalRead;
        }
    }
}
