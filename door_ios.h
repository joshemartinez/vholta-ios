// The door between Swift and Go: one function each way, both with a name and some bytes.
#ifndef VHOLTA_DOOR_H
#define VHOLTA_DOOR_H

// The answer must be freed; size is -1 if it could not be given.
typedef void *(*vhUpFunc)(const char *what, const void *data, int n, int *size);

// vhUse says who answers. It must be called before anything else.
void vhUse(vhUpFunc f);

#endif
