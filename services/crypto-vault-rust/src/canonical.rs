//! Unambiguous, versioned signing transcripts (M-04, M-19).
//!
//! Every signed statement in the vault is encoded as:
//!
//! ```text
//! u32_be(len(domain)) || domain || for each field: u32_be(len(name)) || name || u32_be(len(value)) || value
//! ```
//!
//! Length-prefixing every component makes the encoding injective: no two different field
//! tuples can produce the same bytes, so moving a separator between adjacent fields
//! (`("A|B","C")` vs `("A","B|C")`) yields a different message and a different signature.
//! Field names are included so that reordering or renaming fields is also detected.
//! The domain string carries the statement type and version, so a signature over one
//! statement type can never be replayed as another.

pub struct Transcript {
    buf: Vec<u8>,
}

impl Transcript {
    pub fn new(domain: &str) -> Self {
        let mut t = Self { buf: Vec::with_capacity(256) };
        t.push(domain.as_bytes());
        t
    }

    fn push(&mut self, bytes: &[u8]) {
        // Inputs are bounded by gRPC message limits (16 MiB) so u32 never truncates; saturate
        // defensively anyway so a pathological length can never wrap into a colliding prefix.
        let len = u32::try_from(bytes.len()).unwrap_or(u32::MAX);
        self.buf.extend_from_slice(&len.to_be_bytes());
        self.buf.extend_from_slice(bytes);
    }

    pub fn field(mut self, name: &str, value: impl AsRef<[u8]>) -> Self {
        self.push(name.as_bytes());
        self.push(value.as_ref());
        self
    }

    pub fn finish(self) -> Vec<u8> {
        self.buf
    }
}

#[cfg(test)]
mod tests {
    use super::Transcript;

    #[test]
    fn moving_a_separator_changes_the_encoding() {
        let a = Transcript::new("d").field("serial", "A|B").field("p105", "C").finish();
        let b = Transcript::new("d").field("serial", "A").field("p105", "B|C").finish();
        assert_ne!(a, b);
    }

    #[test]
    fn domain_separates_statement_types() {
        let a = Transcript::new("ACCMIS-COGS-v1").field("x", "1").finish();
        let b = Transcript::new("ACCMIS-S106B-v1").field("x", "1").finish();
        assert_ne!(a, b);
    }
}
