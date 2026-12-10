/**
 * 「取件」：把知识库里的文档映射回**本地素材库**的 Markdown 源文件路径。
 *
 * 目的：开发时把知识库里的材料取回本地原文，直接给编辑器 / AI 工具读 ——
 * 不下载、不经过摘要与抽取层，拿到的就是一手内容。
 *
 * 两条定位路径：
 *  1) **索引**（准）：`/local-vault-index.json` 由 `scripts/build-local-vault-index.py`
 *     扫描本地素材库生成，key 是文件名、value 是绝对路径列表。folder_path 为空的
 *     文档（上传时没分类）只能靠索引定位。
 *  2) **拼接**（兜底）：按运行时配置 `LOCAL_VAULT_ROOTS`（知识库 id → 本地根目录，
 *     可配多个）拼 `根/folder_path/文件名`。folder_path 以根目录名开头时，
 *     改用根目录的父目录拼（KB 里的 folder_path 常自带项目名前缀）。
 *
 * 没配根目录的知识库不显示「取件」入口。
 *
 * 本模块刻意不依赖任何别名/第三方库，方便单测直接引入。
 */
declare global {
  interface Window {
    __RUNTIME_CONFIG__?: {
      MAX_FILE_SIZE_MB?: number;
      MAX_SKILL_BUNDLE_SIZE_MB?: number;
      DEFAULT_LOCALE?: string;
      /** 知识库 id → 本地素材库根目录（绝对路径，可配多个）。 */
      LOCAL_VAULT_ROOTS?: Record<string, string | string[]>;
    };
  }
}

export interface LocalVaultIndex {
  generated_at?: string;
  roots?: string[];
  files?: Record<string, string[]>;
}

/** 本地素材库根目录（按知识库 id）。运行时读取，便于测试注入。 */
export function getLocalVaultRoots(): Record<string, string | string[]> {
  return (typeof window !== 'undefined' && window.__RUNTIME_CONFIG__?.LOCAL_VAULT_ROOTS) || {};
}

/** 某知识库配置的本地根目录列表。 */
export function getVaultRoots(kbId: string | undefined): string[] {
  if (!kbId) return [];
  const raw = getLocalVaultRoots()[kbId];
  if (!raw) return [];
  return (Array.isArray(raw) ? raw : [raw]).filter(Boolean);
}

/** 该知识库是否配了本地素材库根目录（决定「取件」入口是否显示）。 */
export function hasLocalVaultRoot(kbId: string | undefined): boolean {
  return getVaultRoots(kbId).length > 0;
}

function joinPath(root: string, folderPath: string | undefined, fileName: string): string {
  const folder = (folderPath || '').replace(/^\/+|\/+$/g, '');
  const base = folder
    ? `${root.replace(/\/+$/, '')}/${folder}`
    : root.replace(/\/+$/, '');
  return `${base}/${fileName}`;
}

/** 兜底：按根目录 + folder_path 拼候选路径（basename 前缀匹配的排前面）。 */
export function resolveLocalSourceCandidates(
  kbId: string | undefined,
  folderPath: string | undefined,
  fileName: string | undefined,
): string[] {
  if (!fileName) return [];
  const matched: string[] = [];
  const plain: string[] = [];
  for (const root of getVaultRoots(kbId)) {
    const base = root.replace(/\/+$/, '');
    const name = base.split('/').pop() || '';
    const folder = (folderPath || '').replace(/^\/+|\/+$/g, '');
    // folder_path 自带根目录名时，改用根目录的父目录拼
    if (name && (folder === name || folder.startsWith(`${name}/`))) {
      matched.push(joinPath(base.replace(new RegExp(`/${name}$`), ''), folderPath, fileName));
    } else {
      plain.push(joinPath(root, folderPath, fileName));
    }
  }
  return Array.from(new Set([...matched, ...plain]));
}

let indexPromise: Promise<LocalVaultIndex> | null = null;

/** 载入本地索引（开发机生成；生产没有这个文件时返回空索引）。 */
export function loadLocalVaultIndex(): Promise<LocalVaultIndex> {
  if (!indexPromise) {
    indexPromise = fetch('/local-vault-index.json', { cache: 'no-store' })
      .then((r) => (r.ok ? r.json() : {}))
      .catch(() => ({}))
      .then((d) => (d && typeof d === 'object' ? (d as LocalVaultIndex) : {}));
  }
  return indexPromise;
}

/**
 * 取件：算出该文档在本地素材库里的绝对路径；取不到返回 null。
 * 优先用索引（准），其次用 folder_path 拼接（兜底）。
 */
export async function resolveLocalSourcePathAsync(
  kbId: string | undefined,
  folderPath: string | undefined,
  fileName: string | undefined,
): Promise<string | null> {
  if (!fileName) return null;
  const index = await loadLocalVaultIndex();
  const hits = index.files?.[fileName];
  if (hits && hits.length) {
    // 同名文件优先取 folder_path 对得上的那个
    const folder = (folderPath || '').replace(/^\/+|\/+$/g, '');
    if (folder) {
      const matched = hits.find((p) => p.replace(/^\/+/, '').endsWith(folder + '/' + fileName));
      if (matched) return matched;
    }
    return hits[0];
  }
  const candidates = resolveLocalSourceCandidates(kbId, folderPath, fileName);
  return candidates[0] || null;
}

/**
 * 取件（同步，仅按 folder_path 拼接）：绝对路径；取不到返回 null。
 */
export function resolveLocalSourcePath(
  kbId: string | undefined,
  folderPath: string | undefined,
  fileName: string | undefined,
): string | null {
  if (!kbId || !fileName) return null;
  if (!getVaultRoots(kbId).length) return null;
  const candidates = resolveLocalSourceCandidates(kbId, folderPath, fileName);
  return candidates[0] || null;
}
