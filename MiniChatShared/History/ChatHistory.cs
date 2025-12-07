using System.Xml.Linq;
using MiniChatShared.Models;

namespace MiniChatShared.History
{
    /// <summary>
    /// 聊天历史管理类
    /// 负责将聊天消息持久化存储到XML文件中
    /// </summary>
    public class ChatHistory
    {
        // XML文件路径
        private readonly string _xmlFile;
        
        // XML文档对象
        private readonly XDocument _doc;
        
        // 线程同步锁，确保多线程写入安全
        private readonly object _lock = new object();

        /// <summary>
        /// 构造函数
        /// 如果历史文件存在则加载，否则创建新文件
        /// </summary>
        /// <param name="fileName">XML文件名</param>
        public ChatHistory(string fileName)
        {
            _xmlFile = fileName;

            try
            {
                if (File.Exists(_xmlFile))
                {
                    // 加载现有的聊天历史文件
                    _doc = XDocument.Load(_xmlFile);
                }
                else
                {
                    // 创建新的聊天历史文件，根元素为 ChatHistory
                    _doc = new XDocument(new XElement("ChatHistory"));
                    _doc.Save(_xmlFile);
                }
            }
            catch (Exception ex)
            {
                // 如果加载失败，创建新文档
                Console.Error.WriteLine($"加载聊天历史失败: {ex.Message}，创建新文件");
                _doc = new XDocument(new XElement("ChatHistory"));
            }
        }

        /// <summary>
        /// 保存消息到聊天历史
        /// </summary>
        /// <param name="message">要保存的消息对象</param>
        public void SaveMessage(Message message)
        {
            lock (_lock)
            {
                try
                {
                    // 创建消息XML元素
                    var messageElement = new XElement("Message",
                        new XElement("Type", message.Type ?? "Unknown"),
                        new XElement("Nickname", message.Nickname ?? "System"),
                        new XElement("IPAddress", MaskIPAddress(message.IPAddress)),
                        // 对于过长的内容（如图片Base64），只保存占位符
                        new XElement("Content", GetSafeContent(message.Content)),
                        new XElement("Timestamp", message.Timestamp.ToString("yyyy-MM-dd HH:mm:ss"))
                    );

                    // 添加到根元素并保存
                    _doc.Root?.Add(messageElement);
                    _doc.Save(_xmlFile);
                }
                catch (Exception ex)
                {
                    // 保存失败时输出到控制台错误流
                    Console.Error.WriteLine($"保存消息到历史记录失败: {ex.Message}");
                }
            }
        }

        /// <summary>
        /// 获取安全的消息内容（截断过长内容）
        /// </summary>
        private static string GetSafeContent(string? content)
        {
            if (string.IsNullOrEmpty(content))
                return string.Empty;
            
            if (content.Length > 100)
                return "[Large Content]";
            
            return content;
        }

        /// <summary>
        /// 对IP地址进行部分脱敏处理
        /// </summary>
        private static string MaskIPAddress(string? ip)
        {
            if (string.IsNullOrEmpty(ip))
                return "N/A";
            
            // 对IP进行部分脱敏：192.168.1.100 -> 192.168.*.*
            var parts = ip.Split('.');
            if (parts.Length == 4)
            {
                return $"{parts[0]}.{parts[1]}.*.*";
            }
            
            return ip;
        }

        /// <summary>
        /// 获取所有聊天历史消息
        /// </summary>
        /// <returns>消息列表</returns>
        public List<Message> GetAllMessages()
        {
            var messages = new List<Message>();
            
            lock (_lock)
            {
                try
                {
                    var elements = _doc.Root?.Elements("Message");
                    if (elements != null)
                    {
                        foreach (var element in elements)
                        {
                            messages.Add(new Message
                            {
                                Type = element.Element("Type")?.Value ?? "",
                                Nickname = element.Element("Nickname")?.Value,
                                IPAddress = element.Element("IPAddress")?.Value,
                                Content = element.Element("Content")?.Value,
                                Timestamp = DateTime.TryParse(element.Element("Timestamp")?.Value, out var ts) ? ts : DateTime.Now
                            });
                        }
                    }
                }
                catch (Exception ex)
                {
                    Console.Error.WriteLine($"读取聊天历史失败: {ex.Message}");
                }
            }
            
            return messages;
        }
    }
}
