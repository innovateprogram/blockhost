fn main() {
    let config = slint_build::CompilerConfiguration::new()
        .embed_resources(slint_build::EmbedResourcesKind::EmbedFiles);
    slint_build::compile_with_config("ui/app.slint", config).unwrap();
    if std::env::var("CARGO_CFG_TARGET_OS").as_deref() == Ok("windows") {
        let mut res = winresource::WindowsResource::new();
        res.set_icon("assets/blockhost.ico");
        res.set("ProductName", "BlockHost");
        res.set("FileDescription", "BlockHost");
        res.set("CompanyName", "BlockHost");
        res.set("InternalName", "BlockHost");
        res.set("OriginalFilename", "BlockHost.exe");
        res.set("LegalCopyright", "BlockHost");
        if let Ok(windres) = std::env::var("WINDRES") {
            res.set_windres_path(&windres);
        }
        res.compile().unwrap();
    }
}
