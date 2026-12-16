fn main() {
    // the checkout `make app` builds from is the one the app deploys from, until another is chosen
    println!("cargo:rerun-if-env-changed=FOREVER_DEPLOY_DIR");
    println!("cargo:rerun-if-changed=../ui");
    tauri_build::build()
}
