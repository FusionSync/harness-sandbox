import { createTheme, type MantineColorsTuple } from '@mantine/core';

const slate: MantineColorsTuple = [
  '#f8fafc',
  '#f1f5f9',
  '#e2e8f0',
  '#cbd5e1',
  '#94a3b8',
  '#64748b',
  '#475569',
  '#334155',
  '#1e293b',
  '#0f172a',
];

export const theme = createTheme({
  primaryColor: 'slate',
  primaryShade: { light: 9, dark: 7 },
  colors: {
    slate,
  },
  fontFamily:
    '-apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", Arial, sans-serif',
  fontFamilyMonospace:
    'ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, "Liberation Mono", "Courier New", monospace',
  defaultRadius: 'sm',
  headings: {
    fontWeight: '600',
  },
  components: {
    Button: {
      defaultProps: {
        size: 'xs',
      },
    },
    Table: {
      defaultProps: {
        horizontalSpacing: 'sm',
        verticalSpacing: 9,
        highlightOnHover: true,
      },
    },
    Modal: {
      defaultProps: {
        centered: true,
        overlayProps: {
          backgroundOpacity: 0.35,
          blur: 1,
        },
      },
    },
    Drawer: {
      defaultProps: {
        position: 'right',
        overlayProps: {
          backgroundOpacity: 0.25,
        },
      },
    },
    Badge: {
      defaultProps: {
        radius: 'sm',
      },
    },
  },
});
