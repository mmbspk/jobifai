import { useEffect, useRef } from 'react'

/** Illustrative workspace: no authenticated hooks, storage or application submissions. */
export function DashboardPreview() {
  const viewport = useRef<HTMLDivElement>(null)
  const frame = useRef<HTMLIFrameElement>(null)
  useEffect(() => {
    const element = viewport.current
    if (!element || !frame.current) return
    const resize = () => {
      const scale = element.clientWidth / 1128
      if (frame.current) frame.current.style.transform = 'scale(' + scale + ')'
      element.style.height = Math.min(608, 760 * scale) + 'px'
    }
    const observer = new ResizeObserver(resize)
    observer.observe(element)
    resize()
    return () => observer.disconnect()
  }, [])
  return (
    <a href="/product-preview/dashboard.html" className="preview-link-wrap" aria-label="Open the interactive Jobifai dashboard with illustrative data">
      <div className="preview-card">
        <div className="preview-top-strip">Interactive dashboard · Demo data <span aria-hidden="true">↗</span></div>
        <div ref={viewport} className="preview-viewport">
          <iframe ref={frame} title="Jobifai dashboard preview" src="/product-preview/dashboard.html?preview=1"
            sandbox="allow-scripts allow-same-origin" tabIndex={-1} aria-hidden="true" className="dashboard-embed" />
        </div>
      </div>
    </a>
  )
}
