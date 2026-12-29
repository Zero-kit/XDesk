fn main() {
    // Direct Cargo builds skip Tauri's beforeBuildCommand. An empty resource
    // directory lets tauri-build run without requiring a Web or sidecar build.
    std::fs::create_dir_all("target/xdesk-sidecars").expect("create sidecar resource directory");
    let windows =
        tauri_build::WindowsAttributes::new().app_manifest(include_str!("windows/client.manifest"));
    let attrs = tauri_build::Attributes::new().windows_attributes(windows);
    tauri_build::try_build(attrs).expect("failed to run tauri-build");
}
