namespace MiniChatShared.Logging
{
    /// <summary>
    /// 日志记录器类
    /// 提供统一的日志记录功能，支持控制台输出和文件持久化
    /// </summary>
    public class Logger
    {
        // 日志文件路径
        private string _logFile;
        
        // 线程同步锁，确保多线程写入安全
        private readonly object _lock = new object();
        
        // 是否静默模式（不输出到控制台）
        private readonly bool _silent;

        /// <summary>
        /// 构造函数
        /// </summary>
        /// <param name="prefix">日志文件名前缀</param>
        /// <param name="silent">是否静默模式，默认为false</param>
        public Logger(string prefix, bool silent = false)
        {
            _silent = silent;
            // 生成带时间戳的日志文件名，确保每次运行创建新文件
            _logFile = $"{prefix}_Log_{DateTime.Now:yyyyMMdd_HHmmss}.txt";
        }

        /// <summary>
        /// 设置日志文件名（通常在用户登录后调用）
        /// </summary>
        /// <param name="nickname">用户昵称</param>
        public void SetNickname(string nickname)
        {
            _logFile = $"Client_{nickname}_Log_{DateTime.Now:yyyyMMdd_HHmmss}.txt";
        }

        /// <summary>
        /// 记录普通日志
        /// </summary>
        /// <param name="message">日志内容</param>
        public void Log(string message)
        {
            var logEntry = $"[{DateTime.Now:yyyy-MM-dd HH:mm:ss}] {message}";
            
            // 非静默模式下输出到控制台
            if (!_silent)
            {
                Console.WriteLine(logEntry);
            }
            
            // 保存到文件
            SaveToFile(logEntry);
        }

        /// <summary>
        /// 记录警告日志（黄色显示）
        /// </summary>
        /// <param name="message">警告内容</param>
        public void LogWarning(string message)
        {
            var logEntry = $"[{DateTime.Now:yyyy-MM-dd HH:mm:ss}] [WARNING] {message}";
            
            if (!_silent)
            {
                // 使用黄色突出显示警告信息
                Console.ForegroundColor = ConsoleColor.Yellow;
                Console.WriteLine(logEntry);
                Console.ResetColor();
            }
            
            SaveToFile(logEntry);
        }

        /// <summary>
        /// 记录错误日志（红色显示）
        /// </summary>
        /// <param name="message">错误内容</param>
        public void LogError(string message)
        {
            var logEntry = $"[{DateTime.Now:yyyy-MM-dd HH:mm:ss}] [ERROR] {message}";
            
            if (!_silent)
            {
                // 使用红色突出显示错误信息
                Console.ForegroundColor = ConsoleColor.Red;
                Console.WriteLine(logEntry);
                Console.ResetColor();
            }
            
            SaveToFile(logEntry);
        }

        /// <summary>
        /// 将日志保存到文件
        /// 使用锁确保线程安全
        /// </summary>
        /// <param name="logEntry">日志条目</param>
        private void SaveToFile(string logEntry)
        {
            lock (_lock)
            {
                try
                {
                    // 追加写入日志文件
                    File.AppendAllText(_logFile, logEntry + Environment.NewLine);
                }
                catch (Exception ex)
                {
                    // 日志写入失败时输出到控制台错误流
                    Console.Error.WriteLine($"日志写入失败: {ex.Message}");
                }
            }
        }
    }
}
