cmake_minimum_required(VERSION 3.16)
project(xdesk_media VERSION 2.0.0 LANGUAGES C)

set(CMAKE_C_STANDARD 11)
set(CMAKE_C_STANDARD_REQUIRED ON)
set(CMAKE_C_EXTENSIONS OFF)

# Optional manual hint for Windows LGPL FFmpeg builds without pkg-config:
#   cmake -DFFMPEG_ROOT=C:/ffmpeg-lgpl ..
set(FFMPEG_ROOT "" CACHE PATH "Path to LGPL FFmpeg root containing include/ and lib/")

find_package(PkgConfig QUIET)
if(PkgConfig_FOUND AND NOT FFMPEG_ROOT)
    pkg_check_modules(LIBAV IMPORTED_TARGET libavcodec libavutil)
endif()

add_library(xdesk_media SHARED
    xdesk_media_libav.c
    xdesk_media.h
)

target_compile_definitions(xdesk_media PRIVATE XDESK_MEDIA_EXPORTS)
target_include_directories(xdesk_media PUBLIC
    $<BUILD_INTERFACE:${CMAKE_CURRENT_SOURCE_DIR}>
    $<INSTALL_INTERFACE:include>
)

if(TARGET PkgConfig::LIBAV)
    target_link_libraries(xdesk_media PRIVATE PkgConfig::LIBAV)
else()
    foreach(entry AVCODEC_INCLUDE_DIR AVCODEC_LIBRARY AVUTIL_LIBRARY)
        unset(${entry} CACHE)
    endforeach()
    if(FFMPEG_ROOT)
        set(search_options NO_DEFAULT_PATH)
    endif()
    find_path(AVCODEC_INCLUDE_DIR
        NAMES libavcodec/avcodec.h
        HINTS "${FFMPEG_ROOT}/include" ${search_options}
    )
    find_library(AVCODEC_LIBRARY
        NAMES avcodec libavcodec
        HINTS "${FFMPEG_ROOT}/lib" ${search_options}
    )
    find_library(AVUTIL_LIBRARY
        NAMES avutil libavutil
        HINTS "${FFMPEG_ROOT}/lib" ${search_options}
    )

    if(NOT AVCODEC_INCLUDE_DIR OR NOT AVCODEC_LIBRARY OR NOT AVUTIL_LIBRARY)
        message(FATAL_ERROR
            "LGPL libavcodec and libavutil not found. Install FFmpeg development "
            "packages (pkg-config) or pass -DFFMPEG_ROOT=<path-to-lgpl-ffmpeg>."
        )
    endif()

    target_include_directories(xdesk_media PRIVATE "${AVCODEC_INCLUDE_DIR}")
    target_link_libraries(xdesk_media PRIVATE "${AVCODEC_LIBRARY}" "${AVUTIL_LIBRARY}")
endif()

if(NOT CMAKE_CROSSCOMPILING)
    include(CheckCSourceRuns)
    set(CMAKE_REQUIRED_INCLUDES "${CMAKE_CURRENT_SOURCE_DIR}")
    if(TARGET PkgConfig::LIBAV)
        set(CMAKE_REQUIRED_LIBRARIES PkgConfig::LIBAV)
    else()
        list(APPEND CMAKE_REQUIRED_INCLUDES "${AVCODEC_INCLUDE_DIR}")
        set(CMAKE_REQUIRED_LIBRARIES "${AVCODEC_LIBRARY}" "${AVUTIL_LIBRARY}")
    endif()
    unset(XDESK_LIBAV_ALLOWED CACHE)
    check_c_source_runs([=[
        #include "xdesk_media_policy.h"
        int main(void) { return !xdesk_libav_allowed(); }
    ]=] XDESK_LIBAV_ALLOWED)
    if(NOT XDESK_LIBAV_ALLOWED)
        message(FATAL_ERROR "Cannot verify LGPL metadata for both FFmpeg libraries. Check the build and runtime library paths.")
    endif()
endif()

if(MSVC)
    target_compile_options(xdesk_media PRIVATE /W4 /D_CRT_SECURE_NO_WARNINGS)
else()
    target_compile_options(xdesk_media PRIVATE -Wall -Wextra -Wpedantic)
endif()

set_target_properties(xdesk_media PROPERTIES
    OUTPUT_NAME "xdesk_media"
    PREFIX "${CMAKE_SHARED_LIBRARY_PREFIX}"
    C_VISIBILITY_PRESET hidden
)

include(GNUInstallDirs)
install(TARGETS xdesk_media
    RUNTIME DESTINATION "${CMAKE_INSTALL_BINDIR}"
    LIBRARY DESTINATION "${CMAKE_INSTALL_LIBDIR}"
    ARCHIVE DESTINATION "${CMAKE_INSTALL_LIBDIR}"
)
install(FILES xdesk_media.h DESTINATION "${CMAKE_INSTALL_INCLUDEDIR}")

option(XDESK_TEST_OPENH264 "Run integration tests with an LGPL libopenh264-enabled FFmpeg" OFF)
if(XDESK_TEST_OPENH264)
    enable_testing()
    add_executable(test_encoder test_encoder.c)
    target_link_libraries(test_encoder PRIVATE xdesk_media)
    add_test(NAME encoder COMMAND test_encoder)
endif()

option(XDESK_WAYLAND "Enable PipeWire DMA-BUF and VAAPI VPP on Linux" OFF)
if(XDESK_WAYLAND)
    find_package(PkgConfig REQUIRED)
    pkg_check_modules(WAYLAND_MEDIA REQUIRED IMPORTED_TARGET libpipewire-0.3>=0.3.65 libdrm libva>=1.4)
    target_sources(xdesk_media PRIVATE xdesk_wayland.c)
    target_link_libraries(xdesk_media PRIVATE PkgConfig::WAYLAND_MEDIA)
    install(FILES xdesk_wayland.h DESTINATION "${CMAKE_INSTALL_INCLUDEDIR}")
endif()

if(XDESK_WAYLAND AND XDESK_TEST_OPENH264)
    add_executable(test_wayland test_wayland.c)
    target_link_libraries(test_wayland PRIVATE xdesk_media PkgConfig::WAYLAND_MEDIA)
    if(TARGET PkgConfig::LIBAV)
        target_link_libraries(test_wayland PRIVATE PkgConfig::LIBAV)
    else()
        target_include_directories(test_wayland PRIVATE "${AVCODEC_INCLUDE_DIR}")
        target_link_libraries(test_wayland PRIVATE "${AVCODEC_LIBRARY}" "${AVUTIL_LIBRARY}")
    endif()
    add_test(NAME wayland-dmabuf COMMAND test_wayland)
endif()
