using System.Text;
using MiniChatServer.Server;
using MiniChatShared.Constants;

namespace MiniChatServer
{
    /// <summary>
    /// 聊天服务端程序入口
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

            // 创建并启动聊天服务器
            var server = new ChatServer();
            await server.StartAsync();

            // 等待用户按回车键退出
            Console.ReadLine();
        }
    }
}