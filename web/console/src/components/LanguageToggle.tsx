import { SegmentedControl } from '@mantine/core';
import { useTranslation } from 'react-i18next';
import { getCurrentLocale, type SupportedLocale } from '../i18n';

interface LanguageToggleProps {
  fullWidth?: boolean;
}

export function LanguageToggle({ fullWidth = false }: LanguageToggleProps) {
  const { i18n } = useTranslation();
  const current = getCurrentLocale();
  const zhNativeLabel = i18n.getFixedT('zh-CN')('language.zhNative');

  const handleChange = (next: string) => {
    void i18n.changeLanguage(next as SupportedLocale);
  };

  return (
    <SegmentedControl
      size="xs"
      fullWidth={fullWidth}
      value={current}
      onChange={handleChange}
      data={[
        { value: 'en', label: 'EN' },
        { value: 'zh-CN', label: zhNativeLabel },
      ]}
    />
  );
}
