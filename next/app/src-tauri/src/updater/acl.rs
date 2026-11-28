//! On macOS a list is read before the mode bits and is independent of them. Stock home folders
//! carry deny entries (`group:everyone deny delete` on `~`, `~/Library` and
//! `~/Library/Application Support`). Qualifiers are compared as the UUIDs they are stored as,
//! never as numbers, which would take group 0 for user 0.
//!
//! On Linux a POSIX access list's mask is the group bits, so the modes the callers check already
//! shut every named entry out of writing.
#![cfg_attr(not(target_os = "macos"), allow(dead_code))]

/// read or list (1), execute or search (3), readattr (7), readextattr (9), readsecurity (11),
/// synchronize (20), and the kernel's generic execute (22) and generic read (24), which it
/// expands to execute and to the four read rights.
pub(super) const READ_ONLY: u64 =
    1 << 1 | 1 << 3 | 1 << 7 | 1 << 9 | 1 << 11 | 1 << 20 | 1 << 22 | 1 << 24;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub(super) struct Entry {
    pub allow: bool,
    pub who: [u8; 16],
    pub rights: u64,
    pub only_inherit: bool,
}

pub(super) fn admits_others<'a>(
    entries: &'a [Entry],
    allowed: &[[u8; 16]],
) -> Option<(usize, &'a Entry)> {
    entries
        .iter()
        .enumerate()
        .find(|(_, e)| e.allow && e.rights & !READ_ONLY != 0 && !allowed.contains(&e.who))
}

pub(super) fn others(entries: &[Entry], allowed: &[[u8; 16]]) -> Option<String> {
    admits_others(entries, allowed).map(|(i, e)| {
        format!(
            "entry {i} of its access list (`ls -le` shows it) lets another account change {}",
            if e.only_inherit {
                "what is put in it"
            } else {
                "it or what is in it"
            }
        )
    })
}

#[cfg(target_os = "macos")]
pub(super) use sys::{entries, sized, yours};

#[cfg(not(target_os = "macos"))]
pub(super) fn entries(_: &std::fs::File) -> std::io::Result<Vec<Entry>> {
    Ok(vec![])
}

#[cfg(not(target_os = "macos"))]
pub(super) fn yours() -> Result<Vec<[u8; 16]>, String> {
    Ok(vec![])
}

#[cfg(target_os = "macos")]
mod sys {
    use super::Entry;
    use std::ffi::c_void;
    use std::fs::File;
    use std::io;
    use std::os::fd::AsRawFd;
    use std::os::raw::c_int;

    const ACL_TYPE_EXTENDED: c_int = 0x0000_0100;
    const ACL_FIRST_ENTRY: c_int = 0;
    const ACL_NEXT_ENTRY: c_int = -1;
    const ACL_EXTENDED_DENY: c_int = 2;
    const ACL_ENTRY_ONLY_INHERIT: c_int = 1 << 8;

    extern "C" {
        fn acl_get_fd_np(fd: c_int, ty: c_int) -> *mut c_void;
        fn acl_get_entry(acl: *mut c_void, entry_id: c_int, entry: *mut *mut c_void) -> c_int;
        fn acl_get_tag_type(entry: *mut c_void, tag: *mut c_int) -> c_int;
        fn acl_get_permset_mask_np(entry: *mut c_void, mask: *mut u64) -> c_int;
        fn acl_get_flagset_np(obj: *mut c_void, flagset: *mut *mut c_void) -> c_int;
        fn acl_get_flag_np(flagset: *mut c_void, flag: c_int) -> c_int;
        fn acl_get_qualifier(entry: *mut c_void) -> *mut c_void;
        fn acl_free(obj: *mut c_void) -> c_int;
        fn mbr_uid_to_uuid(uid: libc::uid_t, uu: *mut u8) -> c_int;
    }

    pub(in super::super) fn entries(f: &File) -> io::Result<Vec<Entry>> {
        unsafe { *libc::__error() = 0 };
        let acl = unsafe { acl_get_fd_np(f.as_raw_fd(), ACL_TYPE_EXTENDED) };
        if acl.is_null() {
            let e = io::Error::last_os_error();
            return match e.raw_os_error() {
                Some(libc::ENOENT) => Ok(vec![]),
                _ => Err(e),
            };
        }
        let fail = || Err(io::Error::last_os_error());
        let mut out = vec![];
        let mut entry = std::ptr::null_mut();
        let mut which = ACL_FIRST_ENTRY;
        let read = unsafe {
            loop {
                if acl_get_entry(acl, which, &mut entry) != 0 {
                    break Ok(());
                }
                which = ACL_NEXT_ENTRY;
                let mut tag = 0;
                let mut rights = 0u64;
                let mut flags = std::ptr::null_mut();
                if acl_get_tag_type(entry, &mut tag) != 0
                    || acl_get_permset_mask_np(entry, &mut rights) != 0
                    || acl_get_flagset_np(entry, &mut flags) != 0
                {
                    break fail();
                }
                let only_inherit = match acl_get_flag_np(flags, ACL_ENTRY_ONLY_INHERIT) {
                    1 => true,
                    0 => false,
                    _ => break fail(),
                };
                let q = acl_get_qualifier(entry);
                if q.is_null() {
                    break fail();
                }
                let mut who = [0u8; 16];
                std::ptr::copy_nonoverlapping(q.cast::<u8>(), who.as_mut_ptr(), 16);
                acl_free(q);
                out.push(Entry {
                    allow: tag != ACL_EXTENDED_DENY,
                    who,
                    rights,
                    only_inherit,
                });
            }
        };
        unsafe { acl_free(acl) };
        read.map(|()| out)
    }

    pub(in super::super) fn sized(mut call: impl FnMut(&mut [libc::c_char]) -> c_int) -> c_int {
        let mut len = 16 << 10;
        loop {
            let mut buf = vec![0 as libc::c_char; len];
            let r = call(&mut buf);
            if r != libc::ERANGE || len >= 1 << 20 {
                return r;
            }
            len *= 2;
        }
    }

    /// `mbr_uid_to_uuid` makes one up for an unknown user.
    pub(in super::super) fn yours() -> Result<Vec<[u8; 16]>, String> {
        let me = unsafe { libc::geteuid() };
        let mut known = false;
        let r = sized(|buf| unsafe {
            let mut pw: libc::passwd = std::mem::zeroed();
            let mut found: *mut libc::passwd = std::ptr::null_mut();
            let r = libc::getpwuid_r(me, &mut pw, buf.as_mut_ptr(), buf.len(), &mut found);
            known = r == 0 && !found.is_null();
            r
        });
        if r != 0 {
            return Err(format!(
                "looking up user {me}: {}",
                io::Error::from_raw_os_error(r)
            ));
        }
        if !known {
            return Err(format!("user {me} has no account"));
        }
        let uuid = |uid: libc::uid_t| {
            let mut u = [0u8; 16];
            match unsafe { mbr_uid_to_uuid(uid, u.as_mut_ptr()) } {
                0 => Ok(u),
                e => Err(format!(
                    "user {uid}'s UUID: {}",
                    io::Error::from_raw_os_error(e)
                )),
            }
        };
        Ok(vec![uuid(me)?, uuid(0)?])
    }
}

#[cfg(test)]
pub(super) mod tests {
    use super::*;

    pub(in super::super) const ME: [u8; 16] = [7; 16];
    pub(in super::super) const ROOT: [u8; 16] = [
        0xFF, 0xFF, 0xEE, 0xEE, 0xDD, 0xDD, 0xCC, 0xCC, 0xBB, 0xBB, 0xAA, 0xAA, 0, 0, 0, 0,
    ];
    pub(in super::super) const WHEEL: [u8; 16] = [
        0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0, 0, 0, 0,
    ];
    pub(in super::super) const STAFF: [u8; 16] = [
        0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0, 0, 0, 0x14,
    ];
    pub(in super::super) const EVERYONE: [u8; 16] = [
        0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0xAB, 0xCD, 0xEF, 0, 0, 0, 0x0C,
    ];

    pub(in super::super) const LIST: u64 = 1 << 1;
    pub(in super::super) const ADD_FILE: u64 = 1 << 2;
    pub(in super::super) const SEARCH: u64 = 1 << 3;
    pub(in super::super) const DELETE: u64 = 1 << 4;
    pub(in super::super) const ADD_SUBDIRECTORY: u64 = 1 << 5;
    pub(in super::super) const DELETE_CHILD: u64 = 1 << 6;
    pub(in super::super) const READATTR: u64 = 1 << 7;
    pub(in super::super) const WRITEATTR: u64 = 1 << 8;
    const READEXTATTR: u64 = 1 << 9;
    pub(in super::super) const WRITEEXTATTR: u64 = 1 << 10;
    const READSECURITY: u64 = 1 << 11;
    pub(in super::super) const WRITESECURITY: u64 = 1 << 12;
    pub(in super::super) const CHOWN: u64 = 1 << 13;
    const SYNCHRONIZE: u64 = 1 << 20;
    pub(in super::super) const GENERIC_ALL: u64 = 1 << 21;
    const GENERIC_EXECUTE: u64 = 1 << 22;
    pub(in super::super) const GENERIC_WRITE: u64 = 1 << 23;
    const GENERIC_READ: u64 = 1 << 24;

    pub(in super::super) fn entry(allow: bool, who: [u8; 16], rights: u64, only: bool) -> Entry {
        Entry {
            allow,
            who,
            rights,
            only_inherit: only,
        }
    }

    #[test]
    fn entries_are_judged_by_who_and_what_they_allow() {
        let yours = [ME, ROOT];
        let ok = |e: Vec<Entry>| assert_eq!(others(&e, &yours), None, "{e:?}");
        ok(vec![]);
        ok(vec![entry(false, EVERYONE, DELETE, false)]);
        ok(vec![entry(false, EVERYONE, ADD_FILE | DELETE_CHILD, true)]);
        ok(vec![entry(
            true,
            EVERYONE,
            LIST | SEARCH | READATTR | READEXTATTR | READSECURITY | SYNCHRONIZE,
            false,
        )]);
        ok(vec![entry(
            true,
            STAFF,
            GENERIC_READ | GENERIC_EXECUTE,
            true,
        )]);
        ok(vec![entry(true, ME, GENERIC_ALL, false)]);
        ok(vec![entry(true, ROOT, ADD_FILE | CHOWN, true)]);
        for right in [
            ADD_FILE,
            DELETE,
            ADD_SUBDIRECTORY,
            DELETE_CHILD,
            WRITEATTR,
            WRITEEXTATTR,
            WRITESECURITY,
            CHOWN,
            GENERIC_ALL,
            GENERIC_WRITE,
            1 << 30,
        ] {
            for only in [false, true] {
                let e = vec![
                    entry(false, EVERYONE, DELETE, false),
                    entry(true, STAFF, LIST | right, only),
                ];
                let why = others(&e, &yours).unwrap_or_else(|| panic!("{right:#x} {only}"));
                assert!(why.starts_with("entry 1 of its access list"), "{why}");
                assert_eq!(why.ends_with("what is put in it"), only, "{why}");
            }
        }
        assert!(others(&[entry(true, WHEEL, ADD_FILE, false)], &yours).is_some());
        assert!(others(&[entry(true, ME, ADD_FILE, false)], &[]).is_some());
    }
}
