//go:build darwin && cgo

#include <stdint.h>

// trayStart creates the status item. 0: done, 1: one exists, 2: bad icon.
int trayStart(const void *png1x, int n1, const void *png2x, int n2);
// trayStop removes the status item.
void trayStop(void);
// traySetDimmed greys the icon out (1) or draws it normally (0). 0: done, 1: no item.
int traySetDimmed(int on);
// trayMenu replaces the menu with the JSON one. 0: done, 1: no item, 2: bad JSON.
int trayMenu(const char *json, int n);
