import { Button, Menu } from '@mantine/core';
import { Check, Globe } from 'lucide-react';
import { useTranslation } from 'react-i18next';
import { getCurrentLocale, type SupportedLocale } from '../i18n';

export function LanguageToggle() {
  const { i18n } = useTranslation();
  const current = getCurrentLocale();
  const zhT = i18n.getFixedT('zh-CN');
  const zhName = zhT('language.zhName');
  const zhShort = zhT('language.zhShort');

  const handleChange = (next: SupportedLocale) => {
    void i18n.changeLanguage(next);
  };

  return (
    <Menu position="bottom-end" width={148} shadow="md" withArrow={false}>
      <Menu.Target>
        <Button
          variant="subtle"
          color="gray"
          size="xs"
          leftSection={<Globe size={14} />}
          px={8}
        >
          {current === 'zh-CN' ? zhShort : 'EN'}
        </Button>
      </Menu.Target>
      <Menu.Dropdown>
        <Menu.Item
          rightSection={current === 'en' ? <Check size={14} /> : null}
          onClick={() => handleChange('en')}
        >
          English
        </Menu.Item>
        <Menu.Item
          rightSection={current === 'zh-CN' ? <Check size={14} /> : null}
          onClick={() => handleChange('zh-CN')}
        >
          {zhName}
        </Menu.Item>
      </Menu.Dropdown>
    </Menu>
  );
}
