# frozen_string_literal: true

Rails.application.routes.draw do
  get "up" => "rails/health#show", as: :rails_health_check

  get "health" => "health#show", as: :health_check

  root "home#index"
  get "login", to: "sessions#new"
  post "login", to: "sessions#create"
  get "login/second_step", to: "second_steps#new", as: :second_step
  post "login/second_step", to: "second_steps#create"
  post "login/second_step/passkey_options", to: "second_steps#passkey_options", as: :second_step_passkey_options
  post "login/passkey/options", to: "passkey_sign_ins#options", as: :passkey_sign_in_options
  post "login/passkey", to: "passkey_sign_ins#create", as: :passkey_sign_in
  resource :session
  resource :registration, only: [ :new, :create ]
  resource :user_settings, only: [ :show, :update ], controller: "user_settings"
  resource :authenticator_app, only: [ :new, :create, :destroy ]
  resource :recovery_codes, only: [ :show, :create ]
  resources :passkeys, only: [ :create, :update, :destroy ] do
    post :creation_options, on: :collection
    post :proof_options, on: :collection
  end
  resources :api_tokens, only: [ :create, :destroy ]
  post "browser_errors", to: "browser_errors#create", as: :browser_errors
  post "api/child_tokens", to: "child_tokens#create", as: :child_tokens, format: false
  delete "api/child_tokens/:id", to: "child_tokens#destroy", as: :child_token, format: false
  post "api/settings/:operation", to: "settings_api#create", as: :settings_api, format: false,
    constraints: { operation: /[a-z_]+/ }
  post "api/issue_comments", to: "issue_comments#create", as: :issue_comments_api, format: false
  resources :signed_in_clients, only: [ :destroy ]
  post "mcp", to: "mcp#create", as: :mcp, format: false
  match "mcp", to: "mcp#method_not_allowed", via: [ :get, :delete ], as: nil, format: false
  get ".well-known/oauth-protected-resource(/mcp)", to: "oauth/metadata#protected_resource", format: false
  get ".well-known/oauth-authorization-server", to: "oauth/metadata#authorization_server", format: false
  get "oauth/authorize", to: "oauth/authorizations#show", as: :oauth_authorize, format: false
  post "oauth/authorize", to: "oauth/authorizations#create", format: false
  post "oauth/token", to: "oauth/tokens#create", as: :oauth_token, format: false
  post "oauth/register", to: "oauth/registrations#create", as: :oauth_register, format: false
  post "oauth/introspect", to: "oauth/introspections#create", as: :oauth_introspect, format: false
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
  get "invites/:token", to: "invites#edit", as: :invite
  put "invites/:token", to: "invites#update"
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
    get "test_runs", to: "test_runs#start", as: :test_runs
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
    get "evidence/:id", to: redirect("/%{org_slug}/artifacts/%{id}"), constraints: { org_slug: Organization::SLUG, id: /\h{8}-\h{4}-\h{4}-\h{4}-\h{12}/ }
    get "factory_memory", to: "factory_memory#index", as: :factory_memory
    post "factory_memory", to: "factory_memory#create"
    scope "factory_memory/:project", constraints: { project: %r{[^/]+}, name: %r{[^/]+} }, format: false do
      get ":name", to: "factory_memory#show", as: :factory_memory_file
      patch ":name", to: "factory_memory#update"
      delete ":name", to: "factory_memory#destroy"
    end
    get "machines", to: "machines#index", as: :machines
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

      resource :performance, only: [ :show ], controller: "performance" do
        get :transaction
      end

      resources :test_runs, only: [ :index, :show ], param: :run_id, constraints: { run_id: %r{[^/]+} }, format: false
    end

    scope "/settings" do
      resource :organization, only: [ :show, :update ], controller: "organization_settings"
      resources :organization_users, only: [ :index, :create, :update, :destroy ]
      resources :integrations, only: [ :index, :new, :create, :edit, :update, :destroy ]
      resource :agent_session_settings, only: [ :show, :create, :update ], path: "agent_sessions", controller: "agent_session_settings" do
        patch :artifact_retention
        patch :task_lists
        patch :forge_token
        delete :forge_token, action: :remove_forge_token
      end
      resource :capture_setup, only: [ :show ], path: "agent_sessions/setup", controller: "capture_setups"
      resource :user, only: [ :show, :update ], controller: "user_settings"
      resource :user_forge_token, only: [ :update, :destroy ], path: "user/forge_token", controller: "user_tokens",
        defaults: { kind: "forge_token" }
      resource :dev_environment_sign_in, only: [ :update, :destroy ], path: "user/dev_environment_sign_in"
      resource :api_token_settings, only: [ :show ], path: "api_tokens", controller: "api_token_settings"
      resource :email_settings, only: [ :show, :update ], path: "email", controller: "email_settings" do
        post :send_test, path: "test"
      end
      resource :instance_settings, only: [ :show, :update ], path: "instance", controller: "instance_settings" do
        put :dispatchers
      end
    end
    get "settings", to: redirect("/%{org_slug}/settings/organization"), constraints: { org_slug: Organization::SLUG }
  end
end
