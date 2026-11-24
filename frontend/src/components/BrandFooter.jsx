const TECH_TAGS = ['GO BACKEND', 'WEB3', 'TRADING ENGINE', 'BLOCKCHAIN INFRASTRUCTURE']

export default function BrandFooter() {
  return (
    <footer className="app-footer">
      <span className="footer-tagline">ENGINEERED BY GO. BUILT FOR WEB3.</span>
      <div className="footer-tags">
        {TECH_TAGS.map((tag) => (
          <span className="tech-tag" key={tag}>
            {tag}
          </span>
        ))}
      </div>
    </footer>
  )
}
