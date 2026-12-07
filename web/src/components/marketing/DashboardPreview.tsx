import { useEffect, useRef } from 'react'
import { Link } from 'react-router-dom'

/** Illustrative workspace: no authenticated hooks, storage or application submissions. */
export function DashboardPreview({ appHref }: { readonly appHref: string }) {
  const viewport = useRef<HTMLDivElement>(null)
  const frame = useRef<HTMLIFrameElement>(null)
  useEffect(() => {
    const element = viewport.current
    if (!element || !frame.current) return
    const resize = () => {
      const scale = element.clientWidth / 1280
      if (frame.current) frame.current.style.transform = 'scale(' + scale + ')'
      element.style.height = 1148 * scale + 'px'
    }
    const observer = new ResizeObserver(resize)
    observer.observe(element)
    resize()
    return () => observer.disconnect()
  }, [])
  return (
    <Link to={appHref} className="preview-link-wrap" aria-label="Open the Jobifai app">
      <div className="preview-card">
        <div className="preview-top-strip">Dashboard preview · Illustrative data <span>Open app ↗</span></div>
        <div ref={viewport} className="preview-viewport">
          <iframe ref={frame} title="Jobifai dashboard preview" src="/product-preview/dashboard.html?preview=1&v=3"
            sandbox="allow-scripts allow-same-origin" tabIndex={-1} aria-hidden="true" className="dashboard-embed" />
        </div>
      </div>
    </Link>
  )
}
