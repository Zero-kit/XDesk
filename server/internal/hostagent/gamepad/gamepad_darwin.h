#pragma once

#include <stdint.h>

int xdesk_pad_entitled(void);
void *xdesk_pad_open(int slot, const uint8_t *descriptor, int size, uintptr_t token);
void xdesk_pad_activate(void *device, uintptr_t token);
int xdesk_pad_input(void *device, const uint8_t *data, int size);
void xdesk_pad_close(void *device, uintptr_t token, int active);
