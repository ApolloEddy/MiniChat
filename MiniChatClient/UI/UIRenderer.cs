using MiniChatShared.Constants;
using MiniChatShared.Models;

namespace MiniChatClient.UI
{
    /// <summary>
    /// 控制台UI渲染器类
    /// 负责聊天室界面的绘制和消息显示
    /// </summary>
    public class UIRenderer
    {
        // 线程同步锁，确保多线程输出不会混乱
        private readonly object _lock = new object();
        
        // 已显示消息数量计数
        private int _messageCount = 0;
        
        // 最大可见消息数量
        private const int MAX_VISIBLE_MESSAGES = 15;
        
        // 当前用户昵称（用于区分自己和他人的消息）
        private string _currentNickname = string.Empty;

        /// <summary>
        /// 设置当前用户昵称
        /// </summary>
        /// <param name="nickname">用户昵称</param>
        public void SetNickname(string nickname)
        {
            _currentNickname = nickname;
        }

        /// <summary>
        /// 绘制程序标题头部
        /// </summary>
        public void DrawHeader()
        {
            Console.Clear();
            Console.ForegroundColor = ConsoleColor.Cyan;
            Console.WriteLine("╔═══════════════════════════════════════════════════════════════════════╗");
            Console.WriteLine($"║                      {AppVersion.FullVersionString}                         ║");
            Console.WriteLine("╚═══════════════════════════════════════════════════════════════════════╝");
            Console.ResetColor();
        }

        /// <summary>
        /// 绘制聊天界面
        /// 显示用户昵称和操作命令提示
        /// </summary>
        /// <param name="nickname">当前用户昵称</param>
        public void DrawChatInterface(string nickname)
        {
            Console.Clear();
            Console.ForegroundColor = ConsoleColor.Cyan;
            Console.WriteLine("╔═══════════════════════════════════════════════════════════════════════╗");
            Console.WriteLine($"║  聊天室 - {nickname,-58}║");
            Console.WriteLine("╠═══════════════════════════════════════════════════════════════════════╣");
            Console.WriteLine("║  命令: /quit 退出 | /image <路径> 发图 | /file <用户> <路径> 发文件  ║");
            Console.WriteLine("╚═══════════════════════════════════════════════════════════════════════╝");
            Console.ResetColor();
            Console.WriteLine();
        }

        /// <summary>
        /// 绘制聊天消息
        /// 根据发送者区分显示颜色：自己的消息为绿色，他人的消息为黄色
        /// </summary>
        /// <param name="message">消息对象</param>
        public void DrawMessage(Message message)
        {
            lock (_lock)
            {
                var timeStr = message.Timestamp.ToString("HH:mm:ss");
                var isMe = message.Nickname == _currentNickname;

                if (isMe)
                {
                    // 自己发送的消息：绿色时间戳，白色昵称
                    Console.ForegroundColor = ConsoleColor.Green;
                    Console.Write($"[{timeStr}] ");
                    Console.ForegroundColor = ConsoleColor.White;
                    Console.Write($"{message.Nickname}");
                    Console.ForegroundColor = ConsoleColor.DarkGray;
                    Console.Write($" ({message.IPAddress})");
                    Console.ResetColor();
                    Console.WriteLine($": {message.Content}");
                }
                else
                {
                    // 他人发送的消息：黄色时间戳，青色昵称
                    Console.ForegroundColor = ConsoleColor.Yellow;
                    Console.Write($"[{timeStr}] ");
                    Console.ForegroundColor = ConsoleColor.Cyan;
                    Console.Write($"{message.Nickname}");
                    Console.ForegroundColor = ConsoleColor.DarkGray;
                    Console.Write($" ({message.IPAddress})");
                    Console.ResetColor();
                    Console.WriteLine($": {message.Content}");
                }

                _messageCount++;
            }
        }

        /// <summary>
        /// 绘制系统消息（如用户加入/离开通知）
        /// 使用深黄色显示，并用星号标记
        /// </summary>
        /// <param name="content">消息内容</param>
        /// <param name="timestamp">时间戳</param>
        public void DrawSystemMessage(string content, DateTime timestamp)
        {
            lock (_lock)
            {
                Console.ForegroundColor = ConsoleColor.DarkYellow;
                Console.WriteLine($"[{timestamp:HH:mm:ss}] *** {content} ***");
                Console.ResetColor();
            }
        }

        /// <summary>
        /// 显示普通提示消息
        /// </summary>
        /// <param name="message">消息内容</param>
        /// <param name="color">显示颜色</param>
        public void ShowMessage(string message, ConsoleColor color)
        {
            lock (_lock)
            {
                Console.ForegroundColor = color;
                Console.WriteLine(message);
                Console.ResetColor();
            }
        }

        /// <summary>
        /// 显示错误消息（红色显示）
        /// </summary>
        /// <param name="message">错误内容</param>
        public void ShowError(string message)
        {
            lock (_lock)
            {
                Console.ForegroundColor = ConsoleColor.Red;
                Console.WriteLine($"✗ 错误: {message}");
                Console.ResetColor();
            }
        }

        /// <summary>
        /// 清空控制台
        /// </summary>
        public void Clear()
        {
            Console.Clear();
            _messageCount = 0;
        }
    }
}
