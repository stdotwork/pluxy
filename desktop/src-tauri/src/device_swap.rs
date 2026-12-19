use super::*;

#[derive(Debug)]
pub struct Swap {
    pub id: String,
    release: Release,
    source: Source,
    from: (String, u64),
    from_version: String,
    rollback: bool,
    admitted: Admitted,
    held: Option<String>,
}

impl Swap {
    pub fn admitted(&self) -> &Admitted {
        &self.admitted
    }

    pub fn from_version(&self) -> &str {
        &self.from_version
    }

    pub fn verify(&self) -> Result<(), String> {
        verify(&self.admitted.dir, &self.release)?;
        admission::verify_tree(&self.admitted.dir, &self.release.tree)
    }
}

pub(super) fn state_readable(id: &str, from: &Release, to: &Release) -> Result<(), String> {
    let (Some(f), Some(t)) = (&from.state, &to.state) else {
        return Ok(());
    };
    if t.readable_versions.contains(&f.version) {
        return Ok(());
    }
    Err(format!(
        "{id} {} cannot read the state {id} {} writes (version {}; it reads {:?})",
        to.version, from.version, f.version, t.readable_versions
    ))
}

impl Catalog {
    pub fn swaps(&self, id: &str, r: &Release, roots: &dyn Roots) -> bool {
        !self.safe_mode
            && r.tier == "native"
            && self
                .packages
                .get(id)
                .is_some_and(|p| p.active.tier == "native" && p.authorized())
            && self.admitted_record(id, roots).is_ok()
    }

    fn swapping(&self, id: &str, roots: &dyn Roots) -> Result<&Package, String> {
        let p = self
            .packages
            .get(id)
            .ok_or_else(|| format!("{id} is not installed on this device"))?;
        if !self.swaps(id, &p.active, roots) {
            return Err(format!("{id} is not an enabled native tool"));
        }
        Ok(p)
    }

    fn swap(
        &self,
        id: &str,
        release: Release,
        source: Source,
        rollback: bool,
        roots: &dyn Roots,
    ) -> Result<Swap, String> {
        let p = self.swapping(id, roots)?;
        state_readable(id, &p.active, &release)?;
        let (admitted, _) = self.release_record(id, p, &release, roots)?;
        self.dependencies(id, &admitted.imports, roots)?;
        Ok(Swap {
            id: id.into(),
            from: (p.active.sha256.clone(), p.active.installed_at),
            from_version: p.active.version.clone(),
            release,
            source,
            rollback,
            admitted,
            held: None,
        })
    }

    pub fn swap_update(&mut self, c: Candidate, roots: &dyn Roots) -> Result<Swap, String> {
        let result = self.swap_update_inner(&c, roots);
        if let Err(e) = remove_tree(&c.staged) {
            self.cleanup.push(format!("could not delete {e}"));
        }
        if result.is_err() {
            self.collect();
        }
        result
    }

    fn swap_update_inner(&mut self, c: &Candidate, roots: &dyn Roots) -> Result<Swap, String> {
        let id = &c.id;
        let p = self.swapping(id, roots)?;
        if !p.source.same(&c.source) {
            return Err(format!(
                "{id} is installed from {} {}; remove it first to install it from {} {}",
                p.source.kind, p.source.name, c.source.kind, c.source.name
            ));
        }
        if p.active.sha256 == c.release.sha256 {
            return Err(format!("{id} {} is already installed", c.release.version));
        }
        state_readable(id, &p.active, &c.release)?;
        if self.holding.contains_key(id) {
            return Err(format!("an update of {id} is under way already"));
        }
        self.place(c)?;
        let mut s = self.swap(id, c.release.clone(), c.source.clone(), false, roots)?;
        self.holding.insert(id.clone(), c.release.sha256.clone());
        s.held = Some(c.release.sha256.clone());
        Ok(s)
    }

    pub fn swap_rollback(&mut self, id: &str, roots: &dyn Roots) -> Result<Swap, String> {
        let p = self.swapping(id, roots)?;
        let last = p
            .last_good
            .clone()
            .ok_or_else(|| format!("{id} has no earlier release to roll back to"))?;
        let source = p.source.clone();
        self.swap(id, last, source, true, roots)
    }

    pub fn commit_swap(&mut self, s: Swap, roots: &dyn Roots) -> Result<(), String> {
        let result = self.commit_swap_inner(&s, roots);
        self.end_swap(s);
        result
    }

    pub fn swap_current(&self, s: &Swap, roots: &dyn Roots) -> Result<(), String> {
        self.current(s, roots).map(|_| ())
    }

    fn current(&self, s: &Swap, roots: &dyn Roots) -> Result<&Package, String> {
        let id = &s.id;
        let p = self.swapping(id, roots)?;
        if (&p.active.sha256, p.active.installed_at) != (&s.from.0, s.from.1)
            || (s.rollback && p.last_good.as_ref() != Some(&s.release))
        {
            return Err(format!("{id} changed during the swap; try again"));
        }
        let (now, _) = self.release_record(id, p, &s.release, roots)?;
        if now != s.admitted {
            return Err(format!("{id} changed during the swap; try again"));
        }
        self.dependencies(id, &s.admitted.imports, roots)?;
        Ok(p)
    }

    fn commit_swap_inner(&mut self, s: &Swap, roots: &dyn Roots) -> Result<(), String> {
        let id = &s.id;
        let previous = self.current(s, roots)?.clone();
        let p = self.packages.get_mut(id).unwrap();
        let replaced = std::mem::replace(&mut p.active, s.release.clone());
        p.last_good = Some(replaced);
        p.source = s.source.clone();
        p.enabled = true;
        p.admission = Some(Admission::of(&s.admitted));
        p.linux = BTreeMap::new();
        self.drop_consents_naming(id);
        if let Err(e) = self.save() {
            self.packages.insert(id.clone(), previous);
            return Err(e);
        }
        self.collect();
        Ok(())
    }

    pub fn end_swap(&mut self, s: Swap) {
        if s.held.is_some() {
            self.holding.remove(&s.id);
            self.collect();
        }
    }
}
