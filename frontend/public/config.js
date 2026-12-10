// 运行时配置（本地开发默认值，Docker 环境会被 entrypoint 脚本覆盖）
window.__RUNTIME_CONFIG__ = {
  MAX_FILE_SIZE_MB: 50,
  MAX_SKILL_BUNDLE_SIZE_MB: 256,
  // Optional: serve embed on a dedicated origin, e.g. 'https://embed.example.com'
  EMBED_BASE_URL: '',
  // Optional: default UI locale for first-time visitors (zh-CN | en-US | ru-RU | ko-KR | ja-JP)
  DEFAULT_LOCALE: '',
  // 「取件」：知识库 id → 本地 Markdown 素材库根目录（绝对路径）。
  // 配了之后，文档行菜单里会出现「取件」，点击复制本地原文路径（开发时直接读原文）。
  // 不配则该入口不显示。键必须与知识库 id 一致。
  LOCAL_VAULT_ROOTS: {
    'e15f1ef8-a664-43c8-9708-40333144072c':
      '/Users/xzmx/Downloads/知识库/语文/选题/邹老师材料经验/福建省中考考法全面汇总-专项训练/附件',
  },
};
