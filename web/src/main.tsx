import React from 'react'
import ReactDOM from 'react-dom/client'
import { BrowserRouter, Navigate, Route, Routes, useLocation } from 'react-router-dom'
import './styles/base.css'
import './styles/sign.css'
import './styles/app.css'
import './styles/settings.css'
import { AppProvider, useApp } from './lib/app-context'
import { Loading, ToastProvider } from './components/ui'
import Layout from './components/Layout'
import { ErrorBoundary } from './components/ErrorBoundary'
import Login from './pages/Login'
import Overview from './pages/Overview'
import Documents from './pages/Documents'
import DocumentPage from './pages/DocumentPage'
import NewDocument from './pages/NewDocument'
import Templates from './pages/Templates'
import Verify from './pages/Verify'
import Editor from './pages/Editor'
import Sign from './pages/Sign'
import DirectTemplate from './pages/DirectTemplate'
import Settings from './pages/Settings'

function Gate({ children }: { children: React.ReactNode }) {
  const { status, user } = useApp()
  const loc = useLocation()
  if (!status) return <div className="boot"><img src="/favicon.svg" alt="" /><Loading /></div>
  if (status.needs_setup) return <Navigate to="/setup" replace />
  if (!user) return <Navigate to="/login" replace state={{ from: loc.pathname + loc.search }} />
  return <>{children}</>
}

function App() {
  return (
    <Routes>
      {/* Public: the people signing have no account here. */}
      <Route path="/s/:token" element={<ErrorBoundary where="sign"><Sign mode="public" /></ErrorBoundary>} />
      <Route path="/t/:token" element={<ErrorBoundary where="template"><DirectTemplate /></ErrorBoundary>} />
      <Route path="/check" element={<ErrorBoundary where="check"><Verify /></ErrorBoundary>} />

      <Route path="/login" element={<Login mode="login" />} />
      <Route path="/setup" element={<Login mode="setup" />} />
      <Route path="/settings/:tab?" element={<Gate><ErrorBoundary where="settings"><Settings /></ErrorBoundary></Gate>} />
      {/* Full-screen work: placing boxes, signing in the app. */}
      <Route path="/documents/:id/edit" element={<Gate><ErrorBoundary where="editor"><Editor kind="document" /></ErrorBoundary></Gate>} />
      <Route path="/templates/:id/edit" element={<Gate><ErrorBoundary where="editor"><Editor kind="template" /></ErrorBoundary></Gate>} />
      <Route path="/inbox/:rid" element={<Gate><ErrorBoundary where="sign"><Sign mode="inbox" /></ErrorBoundary></Gate>} />
      <Route element={<Gate><ErrorBoundary where="sign"><Layout /></ErrorBoundary></Gate>}>
        <Route path="/" element={<Overview />} />
        <Route path="/new" element={<NewDocument />} />
        <Route path="/documents" element={<Documents />} />
        <Route path="/documents/:id" element={<DocumentPage />} />
        <Route path="/templates" element={<Templates />} />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  )
}

ReactDOM.createRoot(document.getElementById('root')!).render(
  <React.StrictMode>
    <BrowserRouter>
      <ErrorBoundary where="app"><ToastProvider><AppProvider><App /></AppProvider></ToastProvider></ErrorBoundary>
    </BrowserRouter>
  </React.StrictMode>,
)
