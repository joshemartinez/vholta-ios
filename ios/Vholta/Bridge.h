// What Swift sees of the engine (door_ios.h and shell_phone.go) and of Tor (Tor.c).
#ifndef VHOLTA_BRIDGE_H
#define VHOLTA_BRIDGE_H

#include <stdbool.h>

// The answer of both must be freed. It starts with + when it went well and with - when it did not.
typedef void *(*vhUpFunc)(const char *what, const void *data, int n, int *size);
void vhUse(vhUpFunc f);
void *vhDown(char *what, void *data, int n, int *size);

// Starts Tor in a thread of its own, with one argument in each line. The engine is told "tor.ended" if it
// finishes.
bool vhTorStart(const char *lines);

#endif
