use std::cell::RefCell;
use std::path::{Path, PathBuf};

pub(crate) struct TestDir(PathBuf);

impl TestDir {
    pub(crate) fn new(name: &str) -> TestDir {
        let dir =
            std::env::temp_dir().join(format!("pluxy-{name}-{}", crate::managed::random_key()));
        std::fs::create_dir_all(&dir).unwrap();
        TestDir(dir)
    }

    pub(crate) fn own(dir: PathBuf) -> TestDir {
        TestDir(dir)
    }
}

impl std::ops::Deref for TestDir {
    type Target = Path;
    fn deref(&self) -> &Path {
        &self.0
    }
}

impl AsRef<Path> for TestDir {
    fn as_ref(&self) -> &Path {
        &self.0
    }
}

impl Drop for TestDir {
    fn drop(&mut self) {
        let _ = std::fs::remove_dir_all(&self.0);
    }
}

thread_local! {
    static OWNED: RefCell<Vec<TestDir>> = const { RefCell::new(Vec::new()) };
}

pub(crate) fn removed_with_the_test(dir: PathBuf) -> PathBuf {
    OWNED.with(|owned| owned.borrow_mut().push(TestDir::own(dir.clone())));
    dir
}
