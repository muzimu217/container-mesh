import { useEffect, useState } from 'react';
import { type PanelLimit, remainingSeconds } from '../data/panelRequest';
import { useLang } from '../i18n';

export function RetryNotice({ limit }: { limit: PanelLimit }) {
  const { t } = useLang();
  const [, setNow] = useState(Date.now);
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [limit.retryAt]);
  const seconds = remainingSeconds(limit.retryAt);
  return (
    <span className="tabular-nums">
      <strong role="status">{t(limit.failedToken ? 'banner.tokenLimit' : 'banner.rateLimit')}</strong>{' '}
      {seconds ? t('banner.retryIn', { seconds }) : t('banner.retrying')}
    </span>
  );
}
