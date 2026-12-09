use base64::Engine;
use minisign_verify::{Error, PublicKey, Signature, StreamVerifier};
use semver::Version;

pub(super) struct Prepared {
    public_key: PublicKey,
    signature: Signature,
}

pub(super) struct Stream<'a> {
    inner: StreamVerifier<'a>,
    signature: &'a Signature,
}

impl Prepared {
    pub(super) fn new(pubkey_b64: &str, signature_b64: &str) -> Result<Prepared, String> {
        let key_text = decode_b64_utf8(pubkey_b64)
            .map_err(|e| format!("invalid signature public key: {e}"))?;
        let public_key = PublicKey::decode(&key_text)
            .map_err(|e| format!("invalid signature public key: {e}"))?;
        let sig_text =
            decode_b64_utf8(signature_b64).map_err(|e| format!("invalid signature: {e}"))?;
        let signature =
            Signature::decode(&sig_text).map_err(|e| format!("invalid signature: {e}"))?;
        Ok(Prepared {
            public_key,
            signature,
        })
    }

    pub(super) fn stream(&self) -> Result<Stream<'_>, String> {
        let inner = self
            .public_key
            .verify_stream(&self.signature)
            .map_err(|e| match e {
                Error::UnexpectedKeyId => {
                    "the update signature was created with a different key".into()
                }
                Error::UnsupportedLegacyMode => {
                    "legacy non-prehashed update signatures are not supported".into()
                }
                other => format!("invalid update signature: {other}"),
            })?;
        Ok(Stream {
            inner,
            signature: &self.signature,
        })
    }
}

impl Stream<'_> {
    pub(super) fn update(&mut self, bytes: &[u8]) {
        self.inner.update(bytes);
    }

    pub(super) fn finish(mut self, expected_version: &str) -> Result<(), String> {
        self.inner
            .finalize()
            .map_err(|e| format!("the update signature did not verify: {e}"))?;
        verify_signed_version(self.signature.trusted_comment(), expected_version)
    }
}

fn decode_b64_utf8(encoded: &str) -> Result<String, String> {
    let bytes = base64::engine::general_purpose::STANDARD
        .decode(encoded)
        .map_err(|e| e.to_string())?;
    String::from_utf8(bytes).map_err(|e| e.to_string())
}

fn signed_version(trusted_comment: &str) -> Result<&str, String> {
    let mut versions = trusted_comment
        .split('\t')
        .filter_map(|field| field.strip_prefix("version:"));
    let first = versions
        .next()
        .ok_or_else(|| "the update signature does not name a signed version".to_string())?;
    if versions.next().is_some() {
        return Err("the update signature names more than one version".into());
    }
    Ok(first)
}

fn verify_signed_version(trusted_comment: &str, expected_version: &str) -> Result<(), String> {
    let signed = signed_version(trusted_comment)?;
    let got = Version::parse(signed.strip_prefix('v').unwrap_or(signed))
        .map_err(|_| format!("the update signature names an invalid version {signed:?}"))?;
    let want = Version::parse(
        expected_version
            .strip_prefix('v')
            .unwrap_or(expected_version),
    )
    .map_err(|_| format!("invalid expected version {expected_version:?}"))?;
    if got != want {
        return Err(format!(
            "the update was signed for version {signed}, not {expected_version}"
        ));
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    use base64::engine::general_purpose::STANDARD;
    use ed25519_dalek::{Signer, SigningKey};

    struct TestKey {
        signing: SigningKey,
        key_id: [u8; 8],
        pubkey_b64: String,
    }

    impl TestKey {
        fn generate(key_id: [u8; 8]) -> TestKey {
            let mut seed = [0u8; 32];
            getrandom::fill(&mut seed).unwrap();
            let signing = SigningKey::from_bytes(&seed);
            let mut rev = key_id;
            rev.reverse();
            let id_hex = crate::artifact::hex(&rev).to_ascii_uppercase();
            let mut blob = Vec::with_capacity(42);
            blob.extend_from_slice(b"Ed");
            blob.extend_from_slice(&key_id);
            blob.extend_from_slice(signing.verifying_key().as_bytes());
            let text = format!(
                "untrusted comment: minisign public key: {id_hex}\n{}\n",
                STANDARD.encode(&blob)
            );
            TestKey {
                signing,
                key_id,
                pubkey_b64: STANDARD.encode(text.as_bytes()),
            }
        }

        fn sign_raw(&self, payload: &[u8], trusted: &str, prehashed: bool) -> String {
            let (alg, sig_bytes) = if prehashed {
                let digest = blake2b_512(payload);
                (*b"ED", self.signing.sign(&digest).to_bytes())
            } else {
                (*b"Ed", self.signing.sign(payload).to_bytes())
            };
            let mut global_msg = Vec::with_capacity(64 + trusted.len());
            global_msg.extend_from_slice(&sig_bytes);
            global_msg.extend_from_slice(trusted.as_bytes());
            let global = self.signing.sign(&global_msg).to_bytes();
            let mut first = Vec::with_capacity(74);
            first.extend_from_slice(&alg);
            first.extend_from_slice(&self.key_id);
            first.extend_from_slice(&sig_bytes);
            let text = format!(
                "untrusted comment: signature from a pluxy test key\n{}\ntrusted comment: {trusted}\n{}\n",
                STANDARD.encode(&first),
                STANDARD.encode(global)
            );
            STANDARD.encode(text.as_bytes())
        }

        fn sign(&self, payload: &[u8], version: &str) -> String {
            let trusted = format!("timestamp:1700000000\tfile:app\tversion:{version}");
            self.sign_raw(payload, &trusted, true)
        }
    }

    fn blake2b_512(data: &[u8]) -> [u8; 64] {
        const IV: [u64; 8] = [
            0x6a09_e667_f3bc_c908,
            0xbb67_ae85_84ca_a73b,
            0x3c6e_f372_fe94_f82b,
            0xa54f_f53a_5f1d_36f1,
            0x510e_527f_ade6_82d1,
            0x9b05_688c_2b3e_6c1f,
            0x1f83_d9ab_fb41_bd6b,
            0x5be0_cd19_137e_2179,
        ];
        const SIGMA: [[usize; 16]; 10] = [
            [0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15],
            [14, 10, 4, 8, 9, 15, 13, 6, 1, 12, 0, 2, 11, 7, 5, 3],
            [11, 8, 12, 0, 5, 2, 15, 13, 10, 14, 3, 6, 7, 1, 9, 4],
            [7, 9, 3, 1, 13, 12, 11, 14, 2, 6, 5, 10, 4, 0, 15, 8],
            [9, 0, 5, 7, 2, 4, 10, 15, 14, 1, 11, 12, 6, 8, 3, 13],
            [2, 12, 6, 10, 0, 11, 8, 3, 4, 13, 7, 5, 15, 14, 1, 9],
            [12, 5, 1, 15, 14, 13, 4, 10, 0, 7, 6, 3, 9, 2, 8, 11],
            [13, 11, 7, 14, 12, 1, 3, 9, 5, 0, 15, 4, 8, 6, 2, 10],
            [6, 15, 14, 9, 11, 3, 0, 8, 12, 2, 13, 7, 1, 4, 10, 5],
            [10, 2, 8, 4, 7, 6, 1, 5, 15, 11, 9, 14, 3, 12, 13, 0],
        ];
        fn compress(h: &mut [u64; 8], block: &[u8; 128], t: u128, last: bool) {
            let mut m = [0u64; 16];
            for (slot, chunk) in m.iter_mut().zip(block.as_chunks::<8>().0) {
                *slot = u64::from_le_bytes(*chunk);
            }
            let mut v = [0u64; 16];
            v[..8].copy_from_slice(h);
            v[8..].copy_from_slice(&IV);
            v[12] ^= t as u64;
            v[13] ^= (t >> 64) as u64;
            if last {
                v[14] = !v[14];
            }
            let g = |v: &mut [u64; 16], a: usize, b: usize, c: usize, d: usize, x: u64, y: u64| {
                v[a] = v[a].wrapping_add(v[b]).wrapping_add(x);
                v[d] = (v[d] ^ v[a]).rotate_right(32);
                v[c] = v[c].wrapping_add(v[d]);
                v[b] = (v[b] ^ v[c]).rotate_right(24);
                v[a] = v[a].wrapping_add(v[b]).wrapping_add(y);
                v[d] = (v[d] ^ v[a]).rotate_right(16);
                v[c] = v[c].wrapping_add(v[d]);
                v[b] = (v[b] ^ v[c]).rotate_right(63);
            };
            for r in 0..12 {
                let s = &SIGMA[r % 10];
                g(&mut v, 0, 4, 8, 12, m[s[0]], m[s[1]]);
                g(&mut v, 1, 5, 9, 13, m[s[2]], m[s[3]]);
                g(&mut v, 2, 6, 10, 14, m[s[4]], m[s[5]]);
                g(&mut v, 3, 7, 11, 15, m[s[6]], m[s[7]]);
                g(&mut v, 0, 5, 10, 15, m[s[8]], m[s[9]]);
                g(&mut v, 1, 6, 11, 12, m[s[10]], m[s[11]]);
                g(&mut v, 2, 7, 8, 13, m[s[12]], m[s[13]]);
                g(&mut v, 3, 4, 9, 14, m[s[14]], m[s[15]]);
            }
            for i in 0..8 {
                h[i] ^= v[i] ^ v[i + 8];
            }
        }
        let mut h = IV;
        h[0] ^= 0x0101_0000 ^ 64;
        let mut offset = 0usize;
        while data.len().saturating_sub(offset) > 128 {
            let block: &[u8; 128] = data[offset..offset + 128].try_into().unwrap();
            offset += 128;
            compress(&mut h, block, offset as u128, false);
        }
        let mut last = [0u8; 128];
        let rem = &data[offset..];
        last[..rem.len()].copy_from_slice(rem);
        compress(&mut h, &last, data.len() as u128, true);
        let mut out = [0u8; 64];
        for (slot, word) in out.as_chunks_mut::<8>().0.iter_mut().zip(h) {
            *slot = word.to_le_bytes();
        }
        out
    }

    fn verify_chunks(
        pubkey: &str,
        sig: &str,
        chunks: &[&[u8]],
        expected_version: &str,
    ) -> Result<(), String> {
        let prepared = Prepared::new(pubkey, sig)?;
        let mut stream = prepared.stream()?;
        for chunk in chunks {
            stream.update(chunk);
        }
        stream.finish(expected_version)
    }

    #[test]
    fn valid_prehashed_signature_passes_across_chunks_and_equivalent_versions() {
        let key = TestKey::generate([1, 2, 3, 4, 5, 6, 7, 8]);
        let payload = vec![0xab; 200_000];
        let sig = key.sign(&payload, "0.2.0");
        let chunks: Vec<&[u8]> = payload.chunks(17_777).collect();
        verify_chunks(&key.pubkey_b64, &sig, &chunks, "0.2.0").unwrap();
        verify_chunks(&key.pubkey_b64, &sig, &chunks, "v0.2.0").unwrap();

        let v_sig = key.sign(&payload, "v0.2.0");
        verify_chunks(&key.pubkey_b64, &v_sig, &chunks, "0.2.0").unwrap();

        let meta_sig = key.sign(&payload, "0.2.0+a");
        verify_chunks(&key.pubkey_b64, &meta_sig, &chunks, "0.2.0+a").unwrap();
    }

    #[test]
    fn tampered_payload_or_other_key_fails_with_signature_error() {
        let key_id = [9, 8, 7, 6, 5, 4, 3, 2];
        let key = TestKey::generate(key_id);
        let payload = b"authentic update bytes".to_vec();
        let sig = key.sign(&payload, "0.2.0");

        let mut tampered = payload.clone();
        tampered[5] ^= 0x01;
        let err = verify_chunks(&key.pubkey_b64, &sig, &[&tampered], "0.2.0").unwrap_err();
        assert!(err.contains("did not verify"), "{err}");

        let other = TestKey::generate(key_id);
        let other_sig = other.sign(&payload, "0.2.0");
        let err = verify_chunks(&key.pubkey_b64, &other_sig, &[&payload], "0.2.0").unwrap_err();
        assert!(err.contains("did not verify"), "{err}");
    }

    #[test]
    fn legacy_non_prehashed_signature_is_refused() {
        let key = TestKey::generate([1, 1, 2, 2, 3, 3, 4, 4]);
        let payload = b"legacy payload";
        let legacy_sig = key.sign_raw(
            payload,
            "timestamp:1700000000\tfile:app\tversion:0.2.0",
            false,
        );
        let err = verify_chunks(&key.pubkey_b64, &legacy_sig, &[payload], "0.2.0").unwrap_err();
        assert!(err.contains("legacy"), "{err}");
    }

    #[test]
    fn wrong_key_id_is_refused() {
        let key = TestKey::generate([1, 2, 3, 4, 5, 6, 7, 8]);
        let other = TestKey::generate([8, 7, 6, 5, 4, 3, 2, 1]);
        let payload = b"payload";
        let sig = other.sign(payload, "0.2.0");
        let err = verify_chunks(&key.pubkey_b64, &sig, &[payload], "0.2.0").unwrap_err();
        assert!(err.contains("different key"), "{err}");
    }

    #[test]
    fn missing_or_mismatched_signed_version_is_refused_with_version_error() {
        let key = TestKey::generate([0xaa; 8]);
        let payload = b"versioned payload";

        let no_ver = key.sign_raw(payload, "timestamp:1700000000\tfile:app", true);
        let err = verify_chunks(&key.pubkey_b64, &no_ver, &[payload], "0.2.0").unwrap_err();
        assert!(err.contains("does not name"), "{err}");

        let trick = key.sign_raw(
            payload,
            "timestamp:1700000000\tfile:app-version:0.2.0",
            true,
        );
        let err = verify_chunks(&key.pubkey_b64, &trick, &[payload], "0.2.0").unwrap_err();
        assert!(err.contains("does not name"), "{err}");

        let other_ver = key.sign(payload, "0.2.0");
        let err = verify_chunks(&key.pubkey_b64, &other_ver, &[payload], "0.3.0").unwrap_err();
        assert!(err.contains("signed for version"), "{err}");

        let build_a = key.sign(payload, "0.2.0+a");
        let err = verify_chunks(&key.pubkey_b64, &build_a, &[payload], "0.2.0+b").unwrap_err();
        assert!(err.contains("signed for version"), "{err}");
    }
}
