#pragma once
#import <Foundation/Foundation.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>

static inline BOOL XDUseEnglish(void) {
    const char *language = getenv("XDESK_LANGUAGE");
    return language && strncasecmp(language, "en", 2) == 0;
}
static inline NSString *XDText(NSString *zh, NSString *en) {
    return XDUseEnglish() ? en : zh;
}
static inline const char *XDString(const char *zh, const char *en) {
    return XDUseEnglish() ? en : zh;
}
