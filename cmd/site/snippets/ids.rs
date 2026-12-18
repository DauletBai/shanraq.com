use shanraq_core::{Id, InvalidId};

fn main() -> Result<(), InvalidId> {
    let branch = Id::new("BRANCH-04")?;

    assert_eq!(branch.as_str(), "BRANCH-04");
    assert!(Id::new("BRANCH 04").is_err());
    Ok(())
}
