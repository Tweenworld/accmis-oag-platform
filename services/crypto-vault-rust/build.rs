fn main() -> Result<(), Box<dyn std::error::Error>> {
    println!("cargo:rerun-if-changed=../../contracts/proto/vault.proto");
    tonic_build::configure()
        .build_server(true)
        .generate_default_stubs(true)
        .build_client(false)
        .compile_protos(
            &["../../contracts/proto/vault.proto"],
            &["../../contracts/proto"],
        )?;
    Ok(())
}
