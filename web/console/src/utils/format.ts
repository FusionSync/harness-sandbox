import i18n, { getCurrentLocale } from '../i18n';

export function shortId(id?: string | null, length = 8): string {
  if (!id) return '-';
  if (id.length <= length + 4) return id;
  return `${id.slice(0, length)}...`;
}

export function formatDateTime(iso?: string | null): string {
  if (!iso) return '-';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const locale = getCurrentLocale() === 'zh-CN' ? 'zh-CN' : 'en-US';
  return d.toLocaleString(locale, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hour12: false,
  });
}

export function formatRelativeTime(iso?: string | null): string {
  if (!iso) return i18n.t('common.never');
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const diffSec = Math.round((Date.now() - d.getTime()) / 1000);
  if (diffSec < 5) return i18n.t('common.justNow');
  if (diffSec < 60) return i18n.t('common.secondsAgo', { count: diffSec });
  const diffMin = Math.round(diffSec / 60);
  if (diffMin < 60) return i18n.t('common.minutesAgo', { count: diffMin });
  const diffHr = Math.round(diffMin / 60);
  if (diffHr < 24) return i18n.t('common.hoursAgo', { count: diffHr });
  const diffDay = Math.round(diffHr / 24);
  return i18n.t('common.daysAgo', { count: diffDay });
}

export function formatBytesMiB(bytes?: number | null): string {
  if (!bytes || bytes <= 0) return '-';
  return `${Math.round(bytes / (1024 * 1024))} MiB`;
}

export function getErrorMessage(err: unknown): string {
  if (err instanceof Error && err.message) {
    return err.message;
  }
  return i18n.t('common.unexpectedError');
}
