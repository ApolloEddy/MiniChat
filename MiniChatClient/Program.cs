using System.Text;
using MiniChatClient.Client;
using MiniChatShared.Constants;

namespace MiniChatClient
{
    /// <summary>
    /// 聊天客户端程序入口
    /// </summary>
    class Program
    {
        /// <summary>
        /// 主函数 - 应用程序入口点
        /// </summary>
        static async Task Main(string[] args)
        {
            // 设置控制台标题
            Console.Title = AppVersion.FullVersionString;
            
            // 设置控制台编码为UTF-8，支持中文显示
            Console.OutputEncoding = Encoding.UTF8;

            // 创建并启动聊天客户端
            var client = new ChatClient();
            await client.StartAsync();
        }
    }
}