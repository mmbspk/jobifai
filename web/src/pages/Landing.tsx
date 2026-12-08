import { useState } from 'react'
import { Link } from 'react-router-dom'
import { ChevronDown } from 'lucide-react'
import { JobifaiLogo } from '../components/brand/JobifaiLogo'
import { DashboardPreview } from '../components/marketing/DashboardPreview'
import { formatPlanPrice } from '../lib/planPresentation'
import { usePublicPlans } from '../hooks/usePublicPlans'
import type { PublicPlan } from '../api/plans'
import { useAuth } from '../contexts/AuthContext'
import './Landing.css'

const faqs = [
  {
    "question": "What is Jobifai?",
    "answer": "Jobifai is a job-search and application assistant for any profession. It helps you extract your profile from your resume, target roles and locations, score matches out of 10, tailor documents, and review applications before they are submitted."
  },
  {
    "question": "How does Jobifai work?",
    "answer": "Upload your resume, confirm your profile, set your target roles and locations, and connect LinkedIn or SEEK. Jobifai scores opportunities out of 10 and prepares tailored resumes, cover letters, and answers; with review-before-submit or configurable daily limits."
  },
  {
    "question": "Can I control what gets submitted?",
    "answer": "Enable review-before-submit, or configure automatic submission for supported flows with minimum match scores and daily limits. Pause or stop a search at any time. Applications needing a manual step remain available for you to complete."
  },
  {
    "question": "What if I don't like the generated documents?",
    "answer": "Edit saved resume and cover-letter versions, keep your originals, and choose default documents for each target role. Set regional resume styles and letter tone, then preview or download PDFs. With review-before-submit enabled, supported applications wait for your approval."
  }
]

function WelcomeFAQ() {
  const [open, setOpen] = useState<number | null>(null)
  return <div className="faq-list">{faqs.map((faq, index) => (
    <div key={faq.question} className={'faq-item' + (open === index ? ' is-open' : '')}>
      <h3><button type="button" className="faq-trigger" id={'faq-trigger-' + index} aria-expanded={open === index}
        aria-controls={'faq-answer-' + index} onClick={() => setOpen(open === index ? null : index)}>
        <span>{faq.question}</span><ChevronDown className="faq-chevron" size={12} aria-hidden="true" />
      </button></h3>
      <div className="faq-answer" id={'faq-answer-' + index} role="region" aria-labelledby={'faq-trigger-' + index} hidden={open !== index}>
        <div className="faq-answer-inner">{faq.answer}</div>
      </div>
    </div>
  ))}</div>
}

function WelcomePlan({ plan, signedIn }: { readonly plan: PublicPlan; readonly signedIn: boolean }) {
  const trial = plan.id === 'trial'
  return <article className="plan-card">
    <h3 className="plan-name">{plan.name}</h3>
    <div className="plan-price">{plan.credits.toLocaleString()} {trial ? 'trial credits' : 'credits / month'}</div>
    <p className="plan-desc">
      <strong>{formatPlanPrice(plan)}{!trial && plan.unit_amount != null && ' / ' + (plan.interval || 'month')}</strong><br />
      {trial && 'Free for ' + (plan.trial_days ?? 7) + ' days. '}
      {plan.target_role_limit != null ? plan.target_role_limit + ' target roles with individual documents. ' : 'Individual documents for your target roles. '}
      Core controls included.
    </p>
    <Link to={signedIn ? "/settings/plan" : "/register"} className="btn-plan">{signedIn ? "View plan" : "Get started"}<span className="sr-only"> with {plan.name}</span></Link>
  </article>
}

export function Landing() {
  const { user } = useAuth()
  const appHref = user ? "/" : "/login"
  const { data: plans = [] } = usePublicPlans()
  return <div className="welcome-page product-theme">
    <a className="skip-link" href="#welcome-content">Skip to content</a>

  <header className="site-header container">
    <Link to="/welcome" className="brand-link" aria-label="Jobifai home">
      <JobifaiLogo markSize={24} className="brand-wordmark" />
    </Link>

    <nav className="nav-right" aria-label="Primary navigation">
      <a href="#features" className="nav-link nav-hide-mobile">Features</a>
      <a href="#pricing" className="nav-link nav-hide-mobile">Pricing</a>
      <a href="#faq" className="nav-link nav-hide-mobile">FAQ</a>
      {!user && <Link to="/login" className="nav-link">Sign in</Link>}
      <Link to={user ? '/' : '/register'} className="btn-outline-nav">{user ? 'Open dashboard' : 'Register'}</Link>
    </nav>
  </header>

  <main id="welcome-content">
    <section className="hero-section container">
        <div className="pastel-field-wrap" id="pastelField" aria-hidden="true">
          <div className="pastel-field"></div>
        </div>
      <div className="hero-content">
        <h1 className="hero-headline">
          <span className="hero-line-wrap"><span className="hero-line">Your Job Search,</span></span>
          <span className="hero-line-wrap"><span className="hero-line hero-line-2">Automated</span></span>
        </h1>
        <p className="hero-intro">
          Find roles in any profession, prepare tailored documents and manage supported applications, with review and submission controls in your hands.
        </p>
        <div className="hero-cta-wrap">
          <Link to={user ? "/" : "/register"} className="btn-primary">{user ? "Open your dashboard" : "Start your trial"}</Link>
        </div>
      </div>

      <div className="pastel-stage">


        <DashboardPreview appHref={appHref} />
      </div>
    </section>

    <section className="walkthrough-section container" id="how-it-works" aria-labelledby="howTitle">
      <div className="walkthrough-heading"><h2 className="walkthrough-headline" id="howTitle">How it works</h2><p className="walkthrough-intro">From your resume to your next application, with your experience and choices at the centre.</p></div>
      <ol className="walkthrough-list"><li className="walk-step" data-tone="sky"><span className="walk-number" aria-hidden="true">01</span><div><h3 className="walk-title">Upload your resume</h3><p className="walk-copy">Start with your existing resume. Jobifai extracts your experience and skills.</p></div></li>
<li className="walk-step" data-tone="rose"><span className="walk-number" aria-hidden="true">02</span><div><h3 className="walk-title">Confirm your profile</h3><p className="walk-copy">Check the extracted details and add anything missing before you search.</p></div></li>
<li className="walk-step" data-tone="lavender"><span className="walk-number" aria-hidden="true">03</span><div><h3 className="walk-title">Choose your targets</h3><p className="walk-copy">Set the roles, locations and preferences that shape your search.</p></div></li>
<li className="walk-step" data-tone="mint"><span className="walk-number" aria-hidden="true">04</span><div><h3 className="walk-title">Connect a job board</h3><p className="walk-copy">Connect LinkedIn or SEEK to search and prepare supported applications.</p></div></li>
<li className="walk-step" data-tone="peach"><span className="walk-number" aria-hidden="true">05</span><div><h3 className="walk-title">Prepare your documents</h3><p className="walk-copy">Tailor a resume and cover letter, or reuse your saved versions and defaults.</p></div></li>
<li className="walk-step" data-tone="sky"><span className="walk-number" aria-hidden="true">06</span><div><h3 className="walk-title">Review and apply</h3><p className="walk-copy">Review before submission, or configure automatic submission for supported flows.</p></div></li></ol>
    </section>

    <section id="pricing" className="journey-band">
      <div className="container">
        <h2 className="section-headline">Start Your Journey</h2>
        <p className="journey-subhead">Choose the plan that fits your job search needs</p>

        <div className="plans-grid">{plans.map(plan => <WelcomePlan key={plan.id} plan={plan} signedIn={!!user} />)}</div>
<p className="journey-note">
          Credits are used for AI processing, browser automation, and PDF generation. Monthly allowances reset each billing cycle. Subscriber top-ups expire at the end of the billing period.
        </p>
      </div>
    </section>

    <section id="features" className="features-section container">
      <h2 className="section-headline">Features</h2>
      <div className="features-grid">
        <div className="feature-card">
          <div className="feature-icon-tile" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"/>
              <polyline points="9 15 11 17 15 13"/>
            </svg>
          </div>
          <h3 className="feature-title">Review before submit</h3>
          <p className="feature-copy">Enable review-before-submit so supported applications wait for your approval.</p>
        </div>

        <div className="feature-card">
          <div className="feature-icon-tile" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M15 4l5 5L8 21l-5-5z"/>
              <path d="M19 3l2 2"/>
            </svg>
          </div>
          <h3 className="feature-title">AI-powered customization</h3>
          <p className="feature-copy">Tailor your resume and cover letter to a role, or reuse your saved versions.</p>
        </div>

        <div className="feature-card">
          <div className="feature-icon-tile" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <circle cx="12" cy="12" r="9"/>
              <polyline points="12 7 12 12 15 14"/>
            </svg>
          </div>
          <h3 className="feature-title">Save time</h3>
          <p className="feature-copy">Automate repetitive tasks and focus on interviews and career growth.</p>
        </div>

        <div className="feature-card">
          <div className="feature-icon-tile" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <rect x="3" y="3" width="18" height="18" rx="3"/>
              <polyline points="7 15 11 11 14 14 17 9"/>
            </svg>
          </div>
          <h3 className="feature-title">Track your progress</h3>
          <p className="feature-copy">Monitor your applications and see which roles you're best matched for.</p>
        </div>

        <div className="feature-card">
          <div className="feature-icon-tile" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <rect x="5" y="4" width="14" height="17" rx="2"/>
              <line x1="9" y1="9" x2="15" y2="9"/>
              <line x1="9" y1="13" x2="15" y2="13"/>
              <line x1="9" y1="17" x2="13" y2="17"/>
            </svg>
          </div>
          <h3 className="feature-title">Generate from any job URL</h3>
          <p className="feature-copy">Paste a job link or description to get a tailored resume, cover letter, and answers.</p>
        </div>

        <div className="feature-card">
          <div className="feature-icon-tile" aria-hidden="true">
            <svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round">
              <path d="M12 21s-7-4.35-7-10a4 4 0 0 1 7-2.65A4 4 0 0 1 19 11c0 5.65-7 10-7 10z"/>
            </svg>
          </div>
          <h3 className="feature-title">Halal job filter</h3>
          <p className="feature-copy">Optional filtering of roles and employers against Islamic employment ethics.</p>
        </div>
      </div>
    </section>

    <section id="faq" className="faq-section container">
      <h2 className="section-headline">Frequently Asked Questions</h2>
      <WelcomeFAQ />
    </section>
  </main>

  <footer className="site-footer container">
    <div className="footer-inner">
      <Link to="/welcome" className="brand-link" aria-label="Jobifai home">
        <JobifaiLogo markSize={24} className="brand-wordmark" />
      </Link>
      <Link to={appHref} className="footer-contact">{user ? "Open dashboard" : "Sign in"}</Link>
    </div>
  </footer>


  </div>
}
