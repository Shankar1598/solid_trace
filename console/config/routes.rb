# frozen_string_literal: true

Rails.application.routes.draw do
  # Define your application routes per the DSL in https://guides.rubyonrails.org/routing.html

  # Reveal health status on /up that returns 200 if the app boots with no exceptions, otherwise 500.
  # Can be used by load balancers and uptime monitors to verify that the app is live.
  get "up" => "rails/health#show", as: :rails_health_check

  # Deep health check including database and event store connectivity
  get "health" => "health#show", as: :health_check

  # Render dynamic PWA files from app/views/pwa/* (remember to link manifest in application.html.erb)
  # get "manifest" => "rails/pwa#manifest", as: :pwa_manifest
  # get "service-worker" => "rails/pwa#service_worker", as: :pwa_service_worker

  # Defines the root path route ("/")
  root "home#index"
  get "login", to: "sessions#new"
  post "login", to: "sessions#create"
  # Signing in's second step, for a user with Two-factor (SecondStepsController).
  get "login/second_step", to: "second_steps#new", as: :second_step
  post "login/second_step", to: "second_steps#create"
  post "login/second_step/passkey_options", to: "second_steps#passkey_options", as: :second_step_passkey_options
  # Signing in with a Passkey alone (PasskeySignInsController).
  post "login/passkey/options", to: "passkey_sign_ins#options", as: :passkey_sign_in_options
  post "login/passkey", to: "passkey_sign_ins#create", as: :passkey_sign_in
  resource :session
  resource :registration, only: [ :new, :create ]
  resource :user_settings, only: [ :show, :update ], controller: "user_settings"
  # Setting up, confirming and removing the Authenticator app, outside any
  # Organization (AuthenticatorAppsController).
  resource :authenticator_app, only: [ :new, :create, :destroy ]
  resource :recovery_codes, only: [ :show, :create ]
  # The user's Passkeys on Settings → User (PasskeysController).
  resources :passkeys, only: [ :create, :update, :destroy ] do
    post :creation_options, on: :collection
    post :proof_options, on: :collection
  end
  resources :api_tokens, only: [ :create, :destroy ]
  # The tunnel of the frontend's Sentry SDK (BrowserErrorsController).
  post "browser_errors", to: "browser_errors#create", as: :browser_errors
  # Child tokens, which the Dispatcher makes and revokes with its own token
  # (ChildTokensController).
  post "api/child_tokens", to: "child_tokens#create", as: :child_tokens, format: false
  delete "api/child_tokens/:id", to: "child_tokens#destroy", as: :child_token, format: false
  # A comment on an Issue, from a token with issues:comment, such as the
  # Dispatcher's cause report for an Issue Run (IssueCommentsController).
  post "api/issue_comments", to: "issue_comments#create", as: :issue_comments_api, format: false
  # Revoking one of the user's Signed-in clients on Settings → User (SignedInClientsController).
  resources :signed_in_clients, only: [ :destroy ]
  # The MCP server (McpController).
  post "mcp", to: "mcp#create", as: :mcp, format: false
  match "mcp", to: "mcp#method_not_allowed", via: [ :get, :delete ], as: nil, format: false
  # How an MCP client finds where to sign in (Oauth::MetadataController).
  get ".well-known/oauth-protected-resource(/mcp)", to: "oauth/metadata#protected_resource", format: false
  get ".well-known/oauth-authorization-server", to: "oauth/metadata#authorization_server", format: false
  # The approval page (Oauth::AuthorizationsController), and the token and
  # registration endpoints, which any origin may call.
  get "oauth/authorize", to: "oauth/authorizations#show", as: :oauth_authorize, format: false
  post "oauth/authorize", to: "oauth/authorizations#create", format: false
  post "oauth/token", to: "oauth/tokens#create", as: :oauth_token, format: false
  post "oauth/register", to: "oauth/registrations#create", as: :oauth_register, format: false
  # Token introspection (Oauth::IntrospectionsController), for a service
  # with an API token.
  post "oauth/introspect", to: "oauth/introspections#create", as: :oauth_introspect, format: false
  # The device flow: device authorization for a program with no browser
  # (Oauth::DeviceAuthorizationsController), and the device page where the
  # user types its code (Oauth::DevicesController).
  post "oauth/device_authorization", to: "oauth/device_authorizations#create", as: :oauth_device_authorization,
                                     format: false
  get "device", to: "oauth/devices#show", as: :device, format: false
  post "device", to: "oauth/devices#create", format: false
  match "oauth/device_authorization", to: "oauth/device_authorizations#preflight", via: :options, as: nil, format: false
  match "oauth/token", to: "oauth/tokens#preflight", via: :options, as: nil, format: false
  match "oauth/register", to: "oauth/registrations#preflight", via: :options, as: nil, format: false
  post "oauth/revoke", to: "oauth/revocations#create", as: :oauth_revoke, format: false
  match "oauth/revoke", to: "oauth/revocations#preflight", via: :options, as: nil, format: false
  resources :passwords, param: :token
  # An Invite link, where an Invited member sets a password (InvitesController).
  get "invites/:token", to: "invites#edit", as: :invite
  put "invites/:token", to: "invites#update"
  # Where a user in no Organization makes one (OrganizationsController).
  resources :organizations, only: [ :new, :create ]

  scope "/:org_slug" do
    get "overview", to: "overview#show", as: :overview
    get "traces/:trace_id", to: "traces#show", as: :trace, constraints: { trace_id: /\h{32}/ }
    resources :issues, only: [ :index ] do
      collection do
        patch :status, action: :update_status
      end
    end
    get "logs", to: "logs#start", as: :logs
    get "performance", to: "performance#start", as: :performance
    get "fleet", to: "fleet#index", as: :fleet
    get "agent_sessions", to: "agent_sessions#index", as: :agent_sessions
    get "agent_sessions/:id", to: "agent_sessions#show", as: :agent_session, constraints: { id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }
    get "agent_sessions/:id/timeline", to: "agent_sessions#timeline", as: :agent_session_timeline,
      constraints: { id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }, defaults: { format: :json }
    get "agent_sessions/:id/line", to: "agent_sessions#line", as: :agent_session_line,
      constraints: { id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }, defaults: { format: :json }
    get "review_records", to: "review_records#index", as: :review_records
    get "review_records/record", to: "review_records#show", as: :review_record
    get "artifacts", to: "artifacts#index", as: :artifacts
    get "artifacts/:id", to: "artifacts#show", as: :artifact, constraints: { id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }
    get "artifacts/:id/file", to: "artifact_bytes#show", as: :artifact_bytes, constraints: { id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }
    # The PR bodies from before the rename of Evidence files link here.
    get "evidence/:id", to: redirect("/%{org_slug}/artifacts/%{id}"), constraints: { org_slug: Organization::SLUG, id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }
    get "factory_memory", to: "factory_memory#index", as: :factory_memory
    post "factory_memory", to: "factory_memory#create"
    scope "factory_memory/:project", constraints: { project: %r{[^/]+}, name: %r{[^/]+} }, format: false do
      get ":name", to: "factory_memory#show", as: :factory_memory_file
      patch ":name", to: "factory_memory#update"
      delete ":name", to: "factory_memory#destroy"
    end
    get "runs", to: "runs#index", as: :runs
    get "runs/:id", to: "runs#show", as: :run, constraints: { id: /[A-Za-z0-9_-]{1,64}/ }
    get "runs/:id/artifacts", to: "runs#artifacts", as: :run_artifacts, constraints: { id: /[A-Za-z0-9_-]{1,64}/ }
    post "runs/:id/stop", to: "runs#stop", as: :stop_run, constraints: { id: /[A-Za-z0-9_-]{1,64}/ }
    resources :dashboards, only: [ :index, :show, :create, :update, :destroy ] do
      member do
        patch :layout
      end
      resources :charts, only: [ :create, :update, :destroy ], controller: "dashboard_charts" do
        collection do
          post :preview
        end
        member do
          post :duplicate
          get :data
        end
      end
      resources :sections, only: [ :create, :update, :destroy ], controller: "dashboard_sections"
      resources :filters, only: [], controller: "dashboard_filters", param: :name do
        member do
          get :values
        end
      end
    end
    resources :monitors do
      collection do
        post :preview
        post :preview_groups
      end
      member do
        patch :enable
        patch :disable
        post :run
      end
    end
    resources :mentions, only: [ :index ]
    get "organization_users/search", to: "organization_users#search", as: :organization_users_search
    resources :projects, only: [ :index, :new, :create, :show, :update, :destroy ], param: :slug do
      resources :issues, only: [ :show ], param: :number do
        member do
          patch :resolve
          patch :unresolve
          patch :assign
        end
        resources :comments, only: [ :create, :destroy ]
      end

      resources :logs, only: [ :index, :show ] do
        collection do
          get :query
          get :validate
          get :histogram
          get :readable_sql
          post :sql
          post :test, action: :send_test
        end
      end

      resources :keys, only: [ :create, :destroy ], controller: "project_keys" do
        member do
          patch :rotate
        end
      end

      # The Factory section: the Project's Factory settings, tracker routes
      # and schedules, at the Dispatcher. Console has no form to make a
      # schedule: the CLI makes them.
      resource :factory, only: [ :update ], controller: "factory_settings" do
        resource :routes, only: [ :create, :destroy ], controller: "factory_routes"
        resources :schedules, only: [], controller: "factory_schedules", constraints: { id: /[A-Za-z0-9_-]{1,64}/ } do
          member do
            post :pause
            post :continue
          end
        end
      end

      resource :log_transform, only: [ :show, :update ] do
        post :check
        post :preview
        post :restore
      end

      # Performance, and a Transaction's page, named by ?name= since a name
      # may hold any character.
      resource :performance, only: [ :show ], controller: "performance" do
        get :transaction
      end
    end

    scope "/settings" do
      resource :organization, only: [ :show, :update ], controller: "organization_settings"
      resources :organization_users, only: [ :index, :create, :update, :destroy ]
      resources :integrations, only: [ :index, :new, :create, :edit, :update, :destroy ]
      resource :agent_session_settings, only: [ :show, :create, :update ], path: "agent_sessions", controller: "agent_session_settings" do
        patch :artifact_retention
        # The captured repositories whose agents keep their Agent tasks.
        patch :task_lists
        # The tokens with which Console reads the PR states (PullRequestStatesJob).
        patch :forge_token
        delete :forge_token, action: :remove_forge_token
      end
      # How an engineer turns on capture: the CLI, the plugin, managed settings and login (CaptureSetupsController).
      resource :capture_setup, only: [ :show ], path: "agent_sessions/setup", controller: "capture_setups"
      resource :user, only: [ :show, :update ], controller: "user_settings"
      # The user's Personal Bitbucket token for dev environments (UserForgeTokensController).
      resource :user_forge_token, only: [ :update, :destroy ], path: "user/forge_token", controller: "user_forge_tokens"
      # The user's API tokens and the MCP server's URL (ApiTokenSettingsController).
      resource :api_token_settings, only: [ :show ], path: "api_tokens", controller: "api_token_settings"
      # The install's email, for instance admins (EmailSettingsController).
      resource :email_settings, only: [ :show, :update ], path: "email", controller: "email_settings" do
        post :send_test, path: "test"
      end
      # The install's settings, for instance admins (InstanceSettingsController).
      resource :instance_settings, only: [ :show, :update ], path: "instance", controller: "instance_settings"
    end
    get "settings", to: redirect("/%{org_slug}/settings/organization"), constraints: { org_slug: Organization::SLUG }
  end
end
