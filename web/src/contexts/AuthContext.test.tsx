import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { beforeEach, expect, it, vi } from 'vitest'
import { AuthProvider, useAuth } from './AuthContext'
import { applicationInputStore } from '../state/applicationInputStore'

vi.mock('../api/user', () => ({ userApi: { logout: vi.fn(async () => undefined), refresh: vi.fn(), googleLoginUrl: () => '' } }))
vi.mock('../api/client', () => ({ apiGet: vi.fn(async () => ({ id: 'candidate', email: 'c@example.com' })), apiPut: vi.fn() }))
vi.mock('../hooks/useLogs', () => ({ notifyLogout: vi.fn() }))

function SignOut() {
  const { user, logout } = useAuth()
  return <button type="button" onClick={() => void logout()}>{user ? 'Sign out ' + user.id : 'Signed out'}</button>
}

beforeEach(() => {
  sessionStorage.clear()
  localStorage.setItem('access_token', 'token')
  localStorage.setItem('refresh_token', 'refresh')
  applicationInputStore.reset()
})

it('removes application input drafts from memory and sessionStorage on sign-out', async () => {
  const qc = new QueryClient()
  render(<QueryClientProvider client={qc}><AuthProvider><SignOut /></AuthProvider></QueryClientProvider>)
  const button = await screen.findByRole('button', { name: 'Sign out candidate' })
  applicationInputStore.setDraft('candidate', 'req-1', { answer: 'Hobart' })
  expect(sessionStorage.getItem('jobifai:application-input-drafts:candidate')).toContain('Hobart')
  await userEvent.setup().click(button)
  await waitFor(() => expect(screen.getByRole('button', { name: 'Signed out' })).toBeInTheDocument())
  expect(sessionStorage.getItem('jobifai:application-input-drafts:candidate')).toBeNull()
  expect(applicationInputStore.draft('candidate', 'req-1')).toBeUndefined()
})
