import { createTheme, type PaletteMode } from '@mui/material/styles';

/**
 * Modern Material Design 3 inspired theme for TAAS.
 * Light mode uses airy tonal surfaces (#F8FAFD canvas, #FFFFFF containers, #0B57D0 primary).
 * Dark mode uses neutral charcoal surfaces (#131314 canvas, #1E1F20 containers, #A8C7FA primary).
 */
export function buildTheme(mode: PaletteMode) {
  const isLight = mode === 'light';

  return createTheme({
    palette: {
      mode,
      primary: {
        main: isLight ? '#0B57D0' : '#A8C7FA',
        light: isLight ? '#C2E7FF' : '#D3E3FD',
        dark: isLight ? '#0842A0' : '#6EA3F2',
        contrastText: isLight ? '#FFFFFF' : '#062E6F',
      },
      secondary: {
        main: isLight ? '#00639B' : '#7FCFFF',
      },
      success: {
        main: isLight ? '#146C2E' : '#6DD58C',
      },
      warning: {
        main: isLight ? '#B06000' : '#FDD663',
      },
      error: {
        main: isLight ? '#B3261E' : '#F2B8B5',
      },
      background: {
        default: isLight ? '#F8FAFD' : '#131314',
        paper: isLight ? '#FFFFFF' : '#1E1F20',
      },
      divider: isLight ? '#E0E3E7' : '#333537',
      text: {
        primary: isLight ? '#1F1F1F' : '#E3E3E3',
        secondary: isLight ? '#5E5E5E' : '#A8ABB0',
      },
      action: {
        hover: isLight ? 'rgba(11, 87, 208, 0.06)' : 'rgba(168, 199, 250, 0.08)',
        selected: isLight ? '#C2E7FF' : 'rgba(168, 199, 250, 0.16)',
      },
    },
    shape: {
      borderRadius: 12,
    },
    typography: {
      fontFamily: '"Inter", "Noto Sans SC", -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif',
      h5: {
        fontWeight: 600,
        letterSpacing: '-0.02em',
      },
      h6: {
        fontWeight: 600,
        letterSpacing: '-0.015em',
      },
      subtitle1: {
        fontWeight: 600,
      },
      button: {
        textTransform: 'none',
        fontWeight: 500,
        letterSpacing: 0,
      },
    },
    components: {
      MuiCssBaseline: {
        styleOverrides: {
          body: {
            margin: 0,
            WebkitFontSmoothing: 'antialiased',
          },
        },
      },
      MuiButton: {
        styleOverrides: {
          root: {
            borderRadius: 999,
            paddingLeft: 18,
            paddingRight: 18,
            boxShadow: 'none',
            '&:hover': {
              boxShadow: isLight
                ? '0 1px 3px rgba(0, 0, 0, 0.12), 0 1px 2px rgba(0, 0, 0, 0.08)'
                : '0 1px 3px rgba(0, 0, 0, 0.45)',
            },
          },
        },
      },
      MuiPaper: {
        defaultProps: {
          elevation: 0,
        },
        styleOverrides: {
          root: {
            backgroundImage: 'none',
          },
        },
      },
      MuiDialog: {
        styleOverrides: {
          paper: {
            borderRadius: 24,
            padding: 4,
          },
        },
      },
      MuiChip: {
        styleOverrides: {
          root: {
            fontWeight: 500,
          },
        },
      },
      MuiListItemButton: {
        styleOverrides: {
          root: {
            borderRadius: 999,
            marginBottom: 2,
          },
        },
      },
    },
  });
}
