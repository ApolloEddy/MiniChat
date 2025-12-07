namespace MiniChatShared.Constants
{
    /// <summary>
    /// 应用程序版本信息
    /// 提供统一的版本号访问接口
    /// </summary>
    public static class AppVersion
    {
        /// <summary>
        /// 版本号 - 从程序集信息读取
        /// </summary>
        public static string Version => 
            System.Reflection.Assembly.GetExecutingAssembly()
                .GetCustomAttributes(typeof(System.Reflection.AssemblyInformationalVersionAttribute), false)
                .Cast<System.Reflection.AssemblyInformationalVersionAttribute>()
                .FirstOrDefault()?.InformationalVersion ?? "1.0.0-beta";

        /// <summary>
        /// 版本号常量（用于不支持反射的场景）
        /// </summary>
        public const string VersionString = "1.0.0-beta";

        /// <summary>
        /// 版本阶段
        /// </summary>
        public const string Stage = "Beta";

        /// <summary>
        /// 产品名称
        /// </summary>
        public const string ProductName = "MiniChat";

        /// <summary>
        /// 完整版本显示字符串
        /// </summary>
        public static string FullVersionString => $"{ProductName} v{VersionString}";
    }
}
