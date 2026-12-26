#include <stddef.h>
#include "door_ios.h"

static vhUpFunc up;

void vhUse(vhUpFunc f) { up = f; }

void *vhUp(const char *what, const void *data, int n, int *size) {
	*size = -1;
	return up ? up(what, data, n, size) : NULL;
}
